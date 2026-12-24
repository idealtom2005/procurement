# procurement

企业采购系统和嵌在其中的 AI 采购助手，后端用 Go 实现。

- 采购系统：采购申请、按金额多级审批、供应商比价下单、发货收货、开票、三单匹配、放款，供应商准入、物料、用户管理、管理员看板；MySQL / Redis / Kafka / Elasticsearch
- 前端（`web/`）：React + TypeScript + Vite + Ant Design，nginx 托管，`/app/api` 反向代理到 app
- AI 采购助手：
  - 手写 Agent 循环，工具按当前用户的权限查数据，提交申请前由用户确认
  - 对话存 Redis，过长时压缩成摘要
  - 采购制度问答（RAG）：关键字 + 向量混合检索，回答附条款出处
  - 自动评测：`go run ./cmd/eval`，20 道题，每题跑 3 次
  - 异常成交价扫描：程序挑出偏离中位价的成交，大模型查数据后给结论和依据
- 大模型可以直连 DeepSeek，也可以走 [AI 网关](https://github.com/idealtom2005/ai-gateway)，按用户统计用量和控制配额

设计文档：[docs/design.md](docs/design.md)。

## 在线演示

[![宣传片（点击观看）](docs/images/promo-cover.jpg)](https://desktop-hufmb21.tail7ede26.ts.net/#video)

- 官网和宣传片（约 2 分钟）：<https://desktop-hufmb21.tail7ede26.ts.net/>
- 在线体验系统：<https://desktop-hufmb21.tail7ede26.ts.net/app/>，账号和密码请向项目作者索取
- 演示跑在作者自己的电脑上，打不开说明暂时没开

## 架构

![架构](docs/images/p4-10_arch.svg)

| 组件 | 用来做什么 |
|---|---|
| web | nginx：托管编译好的 React 页面，`/app/api` 转给 app（页面在 http://localhost:8000 ，会转到 `/app/`） |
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

助手要用大模型，在本目录的 `.env` 里填密钥（不填的话，其他功能照常用）：

| 变量 | 用来做什么 |
|---|---|
| `LLM_API_KEY` | DeepSeek 密钥 |
| `EMBED_API_KEY`、`EMBED_MODEL` | 火山方舟的向量模型，制度问答用 |
| `LLM_GATEWAY_URL`、`LLM_GATEWAY_KEY` | 走 AI 网关时填，不填就直连 |
| `JWT_SECRET` | 签登录 token 的密钥，对外开放前必须设 |

## 部署到 Kubernetes

本机用 k3d 起一个单节点集群，前端和应用跑在集群里，MySQL、Redis、Kafka 放在集群外，由 Compose 跑。这一套和上面的一键启动互不影响，在线演示跑的是一键启动那一套。

```
浏览器 → 127.0.0.1:8088 → Ingress（Traefik）→ web（nginx）× 2 → app × 2～5
                                                                  ↓
                                 集群外：MySQL、Redis、Kafka（Compose）、Elasticsearch
```

要装 Docker Desktop、PowerShell 7 和 k3d：

```powershell
docker compose up -d --wait elasticsearch # ES 和一键启动共用，索引分开
Copy-Item k8s/.env.example k8s/.env       # 填 JWT_SECRET，大模型密钥可以不填
k8s/up.ps1                                # 构建镜像、建集群、部署，可以重复跑
```

打开 http://127.0.0.1:8088/app/ 。

| 文件 | 内容 |
|---|---|
| `k8s/app.yaml`、`web.yaml` | 应用和前端：滚动更新、探针、停机前的等待、CPU 和内存限额 |
| `k8s/ingress.yaml` | 统一入口 |
| `k8s/hpa.yaml` | 按 CPU 自动伸缩，2～5 个副本 |
| `k8s/app-config.yaml`、`.env` | 做成 ConfigMap 和 Secret；`.env` 不进仓库 |
| `k8s/cluster.yaml`、`middleware.yaml` | 集群本身，和集群外的 MySQL、Redis、Kafka |
| `k8s/lab/` | 下面几个对比实验的脚本 |

### 实测

都在一台电脑上测。压测是 50 并发请求申请详情；前三项固定 2 个副本、各测 3 轮，自动伸缩测了 1 轮。

| 实验 | 改前 | 改后 | 改了什么 |
|---|---|---|---|
| 压测 40 秒，中途更新版本，失败的请求数 | 340 / 296 / 215（共 4508 / 3733 / 3546 个，6%～8%） | 0 / 0 / 0（共 8807 / 8915 / 8713 个） | 就绪探针、停机前等 5 秒、优雅停机（只加就绪探针：157 / 178 / 277 个失败） |
| 两个副本投递 2000 条消息，重复的条数 | 300 / 600 / 200 | 0 / 0 / 0 | `FOR UPDATE SKIP LOCKED` + 读已提交 |
| 压测中删掉一个副本 | | 3.3～4.3 秒补回来，失败 0 | |
| 压测 2.5 分钟 | | 2 个副本约 47 秒扩到 5 个，每秒请求数从 224 升到 287～378；停止约 5 分钟后缩回 2 个 | 自动伸缩 |

- 副本多了 1.5 倍，请求数没有按比例涨：MySQL 和压测程序都在同一台电脑上，压测时 MySQL 自己占了 3 个多核。
- 改前的请求总数只有一半：有些请求连到了已经停掉的副本，一直等到超时，把并发占住了。
- 更新时，进行中的请求最多等 30 秒。助手一次回答最长 90 秒，超过 30 秒的会被切断，要重新问。
- 进程被强杀（来不及收尾）时，仍会失败 80～200 个请求，要等 K8s 发现它没了才不再派请求。
- `SKIP LOCKED` 只防"几个副本同时扫到同一条"。发完、还没标记就崩溃，仍会重发，所以消费端去重不能去掉。
- 数据库停 45 秒：应用变成"未就绪"，不接请求，没有被重启；数据库恢复后 9 秒内自动恢复。

重跑实验（要装 Go）：

```powershell
kubectl delete hpa app; kubectl scale deploy/app --replicas=2     # 前三个实验先固定副本数
docker tag procurement-app:k8s-1 procurement-app:k8s-2            # 同样的代码两个标签，来回换就是一次次真的更新
k3d image import -c procurement procurement-app:k8s-2
k8s/lab/rollout.ps1 -A procurement-app:k8s-1 -B procurement-app:k8s-2
k8s/lab/relay.ps1
k8s/lab/heal.ps1                                                  # 加 -Crash 是强杀进程
kubectl apply -f k8s/hpa.yaml; k8s/lab/hpa.ps1
```

测改前（镜像从加优雅停机之前的提交构建）：

```powershell
git worktree add ../procurement-before d50c166
docker build -t procurement-app:before ../procurement-before; docker tag procurement-app:before procurement-app:before-b
k3d image import -c procurement procurement-app:before procurement-app:before-b
kubectl delete hpa app --ignore-not-found
kubectl apply -f k8s/lab/app-1-bare.yaml                          # 或 app-2-ready.yaml；测完 kubectl apply -f k8s/app.yaml -f k8s/hpa.yaml
k8s/lab/rollout.ps1 -A procurement-app:before -B procurement-app:before-b
```

停掉和删除：

```powershell
k3d cluster stop procurement                          # 停集群；再开用 k3d cluster start procurement
docker compose -f k8s/middleware.yaml stop            # 停这一套的 MySQL、Redis、Kafka
k3d cluster delete procurement                        # 删集群，数据还在；下次 k8s/up.ps1 重建
```

## 开发时：中间件在 Docker，应用在宿主机

```powershell
docker compose up -d mysql redis kafka elasticsearch
go run ./cmd/server        # 读 config.yaml，地址都是 127.0.0.1
```

`app` 容器和宿主机上的 `go run ./cmd/server` 都占 8080，同时只能起一个（`docker compose stop app`）。

改前端时（要装 Node）：`cd web; npm install; npm run dev`，打开 http://localhost:5173/app/ ，`/app/api` 由 Vite 转给 8080。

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
