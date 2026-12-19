# procurement

采购业务系统（P1）和嵌在其中的采购智能助手（P2），Go 实现。

- P1：采购申请、按金额多级审批、下单、收货、发票三单匹配，供应商准入、物料、用户管理、管理员看板；MySQL / Redis / Kafka / Elasticsearch
- 前端（`web/`）：React + TypeScript + Vite + Ant Design，nginx 托管，`/api` 反向代理到 app
- P2：基于 LLM 的采购助手，工具调用、RAG、人工确认（还没做）

设计文档：[docs/design.md](docs/design.md)。

## 架构

![架构](docs/images/p4-10_arch.svg)

| 组件 | 用来做什么 |
|---|---|
| web | nginx：托管编译好的 React 页面，`/api` 转给 app（页面在 http://localhost:8000） |
| app | Go 服务（gin + GORM），分层：中间件 → handler → service → repository；同一个进程里还跑投递程序和两个消费者 |
| MySQL | 所有业务数据；`outbox_event` 本地消息表，和业务写在同一个事务里 |
| Redis | 供应商详情缓存（Cache Aside）、幂等键（`SET NX`） |
| Kafka | `pr.approved`：申请批准 → 生成待下单；`material.changed`：物料修改 → 同步到 ES |
| Elasticsearch | 物料搜索（IK 中文分词 + 同义词）；挂了退回 MySQL `LIKE` |

## 一键启动

只需要装 Docker（Windows 上是 Docker Desktop），不用装 Go。在本目录：

```powershell
docker compose up -d --build
```

第一次要先构建镜像（下载 Go 依赖、编译，约 2 分钟），之后空数据卷起到能用约 50 秒。启动顺序由 compose 保证：

![启动顺序](docs/images/p4-10_startup.svg)

1. MySQL 第一次启动（数据卷是空的）时，建库 `procurement_p1`，执行 `migrations/` 下的建表 SQL。
2. MySQL、ES 健康后跑 `init`：`seed` 写账号、供应商、物料（可以重复跑）；`esindex -if-empty` 在 ES 是空的时候把物料导进去。跑完退出。
3. `init` 成功退出，Redis、Kafka 健康后起 `app`：建 Kafka topic、建 ES 索引，监听 8080。
4. `app` 健康后起 `web`：浏览器打开 http://localhost:8000 ，用下面的开发账号登录（zhangsan 申请人、lisi / zhouba 1 级审批、wangwu 2 级、zhaoliu 3 级、chenqi / wushi 采购员、admin 管理员）。

一个请求从页面到数据库怎么走：

![前端请求链路](docs/images/p6-1_frontend.svg)

看状态和日志：

```powershell
docker compose ps -a        # init 应该是 Exited (0)，其他 healthy
docker compose logs -f app
```

跑一个请求（账号见 `internal/devdata`，所有账号密码相同）：

```powershell
$pw = "<devdata.DevPassword 的值>"
$login = Invoke-RestMethod -Method Post http://127.0.0.1:8080/api/v1/auth/login -ContentType 'application/json' -Body (@{username='zhangsan'; password=$pw} | ConvertTo-Json)
Invoke-RestMethod "http://127.0.0.1:8080/api/v1/materials?q=显示屏" -Headers @{Authorization = "Bearer $($login.data.token)"}
```

搜"显示屏"能搜到"27 寸显示器"（同义词），说明走的是 ES。

停掉和清空：

```powershell
docker compose down        # 停掉、删容器，数据卷保留
docker compose down -v     # 连数据卷一起删，下次 up 就是全新的
```

国外网络拉 Go 依赖：`docker compose build --build-arg GOPROXY=https://proxy.golang.org,direct`。

## 开发时：中间件在 Docker，应用在宿主机

```powershell
docker compose up -d mysql redis kafka elasticsearch
go run ./cmd/server        # 读 config.yaml，地址都是 127.0.0.1
```

`app` 容器和宿主机上的 `go run ./cmd/server` 都占 8080，同时只能起一个（`docker compose stop app`）。

改前端时（要装 Node）：`cd web; npm install; npm run dev`，打开 http://localhost:5173 ，`/api` 由 Vite 转给 8080。

| 中间件 | 宿主机地址 | 容器里的地址 |
|---|---|---|
| MySQL | 127.0.0.1:3307（root / root） | mysql:3306 |
| Redis | 127.0.0.1:6380 | redis:6379 |
| Kafka | 127.0.0.1:9094 | kafka:9092 |
| ES | http://127.0.0.1:9200 | http://elasticsearch:9200 |

宿主机端口用 3307、6380，是因为本机已有原生 MySQL、Redis 占了 3306、6379。容器里的地址由 compose 的环境变量（`MYSQL_DSN`、`REDIS_ADDR`、`KAFKA_BROKERS`、`ES_ADDR`）覆盖 `config.yaml`。

其他命令（都在本目录跑）：

```powershell
go test -race ./...         # 要先起 MySQL；连不上 MySQL / ES 的测试会跳过
go run ./cmd/esindex        # 删掉 ES 物料索引重建、全量导入（改了 mapping 时用）
go run ./cmd/demo           # 跑完整个采购故事（会清空单据表！）
```

## 已知限制

- 建表靠 MySQL 镜像的 initdb，只在数据卷是空的时候执行：以后加 `002_xxx.sql`，已有数据卷不会执行，要换成迁移工具（golang-migrate 等，记录执行到第几个版本）。
- 密码、JWT 密钥是本地开发用的，`config.yaml` 是 debug 模式；上线要用环境变量传密钥、`server.mode: release`。
- 每个中间件都是单节点，没有副本。
