# 压测 40 秒，第 10 秒换版本，看失败了几个请求。在 projects/procurement 下跑：
#   k8s/lab/rollout.ps1 -A procurement-app:before -B procurement-app:before-b
# A、B 是同样的代码、两个标签：来回换，每一轮都是一次真的更新
param([string]$A, [string]$B, [int]$Rounds = 3)
if (kubectl get hpa app --ignore-not-found) { throw '先关掉自动伸缩，固定 2 个副本：kubectl delete hpa app; kubectl scale deploy/app --replicas=2' }
go build -o "$env:TEMP\loadtest.exe" ./cmd/loadtest
$env:NO_PROXY = '127.0.0.1,localhost'
for ($i = 1; $i -le $Rounds; $i++) {
    $now = kubectl get deploy app -o jsonpath='{.spec.template.spec.containers[0].image}'
    $next = $now -eq $A ? $B : $A
    $job = Start-ThreadJob { & "$env:TEMP\loadtest.exe" -base http://127.0.0.1:8088/app -path /api/v1/purchase-requests/1 -c 50 -d 40s }
    Start-Sleep 10
    kubectl set image deploy/app app=$next | Out-Null
    kubectl rollout status deploy/app --timeout=90s | Select-Object -Last 1 | Out-Null
    # 新副本起不来时，旧的会一直服务，失败数也是 0，但那是假的
    if ($LASTEXITCODE) { throw "更新没有完成，这一轮不算，看看 kubectl get pods" }
    "第 $i 轮  $now → $next"
    Receive-Job $job -Wait -AutoRemoveJob
    Start-Sleep 20 # 等旧副本走干净，不影响下一轮
}
