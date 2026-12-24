# 一条命令把 K8s 这一套起起来，可以重复跑。在 projects/procurement 下（PowerShell 7）：
#   k8s/up.ps1
# 要先装 Docker Desktop 和 k3d（scoop install k3d），并把 k8s/.env.example 复制成 k8s/.env 填好
# ES 用的是 compose.yaml 那份，要先起着：docker compose up -d --wait elasticsearch
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true # 任何一条命令失败就停
Set-Location "$PSScriptRoot/.."
if (-not (Test-Path k8s/.env)) { throw '先把 k8s/.env.example 复制成 k8s/.env，填好 JWT_SECRET' }

# 1. 镜像。改了代码重新部署时，把 app.yaml、web.yaml 里的标签和这里一起加一，K8s 靠标签变化知道要更新
docker build -t procurement-app:k8s-1 .
docker build -t procurement-web:k8s-1 ./web

# 2. 集群外面的 MySQL、Redis、Kafka；init 写好账号和主数据就退出
docker compose -f k8s/middleware.yaml up -d --wait mysql redis kafka
docker compose -f k8s/middleware.yaml run --rm init # 用 run：init 失败这里就会停；up 不管它的退出码

# 3. 集群。k3d 看不到本机 Docker 里的镜像，要导进去
if (-not (k3d cluster list -o json | ConvertFrom-Json | Where-Object name -EQ 'procurement')) {
    k3d cluster create --config k8s/cluster.yaml
}
kubectl config use-context k3d-procurement
k3d image import -c procurement procurement-app:k8s-1 procurement-web:k8s-1

# 4. 配置和密钥，再是应用、前端、入口、自动伸缩
$changed = @(
    kubectl create configmap app-config --from-file=config.yaml=k8s/app-config.yaml --dry-run=client -o yaml | kubectl apply -f -
    kubectl create secret generic app-secret --from-env-file=k8s/.env --dry-run=client -o yaml | kubectl apply -f -
) -match 'configured'
kubectl apply -f k8s/app.yaml -f k8s/web.yaml -f k8s/hpa.yaml -f k8s/ingress.yaml
if ($changed) { kubectl rollout restart deploy/app } # 配置只在启动时读，改了要换一批副本
kubectl rollout status deploy/app --timeout=180s
kubectl rollout status deploy/web --timeout=180s
kubectl get pods
# 新集群里 Traefik 要自己下载、启动，比应用慢，等到页面真的能打开
$url = 'http://127.0.0.1:8088/app/' # 不写 localhost：它会先试 IPv6，本机上要等很久才换回来
$ok = $false
for ($i = 0; $i -lt 60 -and -not $ok; $i++) {
    try { $ok = (Invoke-WebRequest $url -NoProxy -TimeoutSec 3).StatusCode -eq 200 } catch { Start-Sleep 2 }
}
if (-not $ok) { throw "应用起来了，但入口打不开，看看：kubectl get pods -n kube-system" }
"打开 $url"
