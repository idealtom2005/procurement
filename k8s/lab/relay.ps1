# 往消息表放 2000 条测试消息，等投递程序发完，数 Kafka 里实际多了几条。多出来的就是重复投递。
#   k8s/lab/relay.ps1
# 用单独的 topic relay.test，没人消费，不影响业务
param([int]$N = 2000, [int]$Rounds = 3)
if (kubectl get hpa app --ignore-not-found) { throw '先关掉自动伸缩，固定 2 个副本：kubectl delete hpa app; kubectl scale deploy/app --replicas=2' }
function Invoke-Sql($q) { docker exec procurement-k8s-mysql-1 mysql -uroot -proot -N -e $q procurement_k8s 2>$null }
function Get-Count { # 三个分区的末尾位置加起来 = 这个 topic 一共收到几条
    $sum = 0
    docker exec procurement-k8s-kafka-1 /opt/kafka/bin/kafka-get-offsets.sh --bootstrap-server localhost:9092 --topic relay.test |
        ForEach-Object { $sum += [int]($_ -split ':')[2] }
    $sum
}
docker exec procurement-k8s-kafka-1 /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 --create --if-not-exists --topic relay.test --partitions 3 2>$null | Out-Null
"副本数：$(kubectl get deploy app -o jsonpath='{.status.readyReplicas}')，镜像：$(kubectl get deploy app -o jsonpath='{.spec.template.spec.containers[0].image}')"
for ($i = 1; $i -le $Rounds; $i++) {
    $before = Get-Count
    Invoke-Sql "SET SESSION cte_max_recursion_depth=100000; INSERT INTO outbox_event(topic,msg_key,payload) WITH RECURSIVE s(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM s WHERE n<$N) SELECT 'relay.test', n, JSON_OBJECT('n',n) FROM s"
    $t = Get-Date
    while ([int](Invoke-Sql "SELECT COUNT(*) FROM outbox_event WHERE topic='relay.test' AND status=0") -gt 0) { Start-Sleep -Milliseconds 300 }
    $sec = ((Get-Date) - $t).TotalSeconds
    Start-Sleep 2
    $sent = (Get-Count) - $before
    "第 $i 轮  消息 $N 条，Kafka 收到 $sent 条，重复 $($sent - $N) 条，约 $($sec.ToString('0.0')) 秒发完"
}
Invoke-Sql "DELETE FROM outbox_event WHERE topic='relay.test'"
