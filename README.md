# procurement

采购业务系统（P1）和嵌在其中的采购智能助手（P2），Go 实现。

- P1：采购申请、审批流、订单、收货，MySQL / Redis / Kafka / ES
- P2：基于 LLM 的采购助手，工具调用、RAG、人工确认

README 和架构图在部署阶段补全。设计文档：[docs/design.md](docs/design.md)。

## 本地运行（开发中）

先打开 Docker Desktop。本目录的 compose.yaml 起 MySQL（3307）和 Redis（6380），第一次运行先建库建表：

```powershell
docker compose up -d
docker exec t5-mysql-1 mysql -uroot -proot -e "CREATE DATABASE IF NOT EXISTS procurement_p1 DEFAULT CHARSET utf8mb4"
Get-Content -Raw -Encoding UTF8 migrations\001_schema.sql | docker exec -i t5-mysql-1 mysql -uroot -proot --default-character-set=utf8mb4 procurement_p1
```

然后：

```powershell
go run ./cmd/seed      # 写入本地开发账号、供应商、物料，密码见 internal/devdata
go run ./cmd/demo      # 一条命令跑完整个采购故事（会清空单据表）
go run ./cmd/server    # 监听 :8080
curl.exe http://127.0.0.1:8080/healthz
```
