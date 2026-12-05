# 4-10：应用镜像。两阶段构建：第一阶段带 Go 编译器编译，第二阶段只放编译好的程序。
# 最后的镜像里没有 Go 和源码，从约 400MB 降到几十 MB。

# ---------- 第一阶段：编译 ----------
FROM golang:1.27-alpine AS build
WORKDIR /src
# 国内拉依赖走代理；在国外可以 docker compose build --build-arg GOPROXY=https://proxy.golang.org,direct
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=$GOPROXY CGO_ENABLED=0
# 先只拷 go.mod、go.sum 下载依赖：只改代码不改依赖时，这一层用缓存，不用重新下载
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 三个程序：server 是服务本身；seed 写账号和主数据、esindex 把物料导进 ES，由 compose 的 init 跑。
# -tags timetzdata 把时区数据编进程序，镜像里不装 tzdata 也能用 TZ=Asia/Shanghai
RUN go build -tags timetzdata -o /out/server ./cmd/server \
 && go build -tags timetzdata -o /out/seed ./cmd/seed \
 && go build -tags timetzdata -o /out/esindex ./cmd/esindex

# ---------- 第二阶段：运行 ----------
FROM alpine:3.22
WORKDIR /app
COPY --from=build /out/ ./
# 程序按相对路径读 config.yaml；里面的 127.0.0.1 地址由 compose 的环境变量覆盖
COPY config.yaml ./
ENV TZ=Asia/Shanghai
EXPOSE 8080
CMD ["./server"]
