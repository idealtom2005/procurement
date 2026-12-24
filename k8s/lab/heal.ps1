# 压测时删掉一个副本，看多久补回来、失败几个请求。
#   k8s/lab/heal.ps1          删除（副本会先收尾再走）
#   k8s/lab/heal.ps1 -Crash   从节点上强杀进程，模拟突然崩溃：来不及收尾，会有请求失败
param([switch]$Crash, [int]$Rounds = 3)
$node = 'k3d-procurement-server-0'
function Get-Ready($except) { # 就绪的有几个，不算 $except
    @((kubectl get pods -l app=app -o json | ConvertFrom-Json).items | Where-Object {
            $_.metadata.name -ne $except -and ($_.status.conditions | Where-Object { $_.type -eq 'Ready' -and $_.status -eq 'True' }) }).Count
}
if (kubectl get hpa app --ignore-not-found) { throw '先关掉自动伸缩，固定 2 个副本：kubectl delete hpa app; kubectl scale deploy/app --replicas=2' }
go build -o "$env:TEMP\loadtest.exe" ./cmd/loadtest
for ($i = 1; $i -le $Rounds; $i++) {
    $job = Start-ThreadJob { & "$env:TEMP\loadtest.exe" -base http://127.0.0.1:8088/app -path /api/v1/purchase-requests/1 -c 50 -d 25s }
    Start-Sleep 5
    $old = (kubectl get pods -l app=app -o name | Select-Object -First 1) -replace 'pod/', ''
    $t = Get-Date
    if ($Crash) {
        $id = docker exec $node crictl ps -q --name '^app$' | Select-Object -First 1
        docker exec $node kill -9 (docker exec $node crictl inspect -o go-template --template '{{.info.pid}}' $id)
        $old = ''
        while ((Get-Ready $old) -ge 2) { Start-Sleep -Milliseconds 50 } # 先等 K8s 发现少了一个
    } else {
        kubectl delete pod $old --wait=false | Out-Null
    }
    while ((Get-Ready $old) -lt 2) { Start-Sleep -Milliseconds 100 }
    "第 $i 轮  $(((Get-Date) - $t).TotalSeconds.ToString('0.0')) 秒后重新有 2 个就绪"
    Receive-Job $job -Wait -AutoRemoveJob
    Start-Sleep ($Crash ? 60 : 10) # 连着崩溃，K8s 会越等越久才重启，隔开一些
}
