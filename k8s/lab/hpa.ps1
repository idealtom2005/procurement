# 压测 2.5 分钟再停下，看副本数怎么变。每 15 秒一行。
#   k8s/lab/hpa.ps1
param([int]$C = 50, [int]$LoadSteps = 10, [int]$IdleSteps = 26, [string]$Path = '/api/v1/purchase-requests/1')
go build -o "$env:TEMP\loadtest.exe" ./cmd/loadtest
$t0 = Get-Date
function Show($what) {
    $h = kubectl get hpa app -o json | ConvertFrom-Json
    $cpu = $h.status.currentMetrics[0].resource.current.averageUtilization
    '{0,4:0}s  副本 {1}  平均 CPU {2,4}%  {3}' -f ((Get-Date) - $t0).TotalSeconds, $h.status.currentReplicas, $cpu, $what
}
Show '开始'
for ($i = 0; $i -lt $LoadSteps; $i++) {
    $o = & "$env:TEMP\loadtest.exe" -base http://127.0.0.1:8088/app -path $Path -c $C -d 15s
    Show (($o -split '：')[1])
}
Show '停止压测'
$last = 0
for ($i = 0; $i -lt $IdleSteps; $i++) { Start-Sleep 15; Show '' }
