-- 6-1：采购目录只留约 200 个物料（都有供应商报价，见 internal/devdata/quotes.go 的 QuotedCodes），
-- 其余批量物料（4-5、4-9 做实验时 cmd/bulkmaterial 造的 10 万个）停用：历史单据照常显示，但搜不到、不能申请。
-- 新数据卷上还没有批量物料，这个文件什么也不改。已有数据卷手动跑一次，再全量重建 ES 索引（停用状态要同步到 ES）：
--   Get-Content migrations/004_trim_catalog.sql | docker exec -i t5-mysql-1 mysql -uroot -proot procurement_p1
--   go run ./cmd/esindex

-- 按 UTF-8 读这个文件里的中文注释：用命令行管道执行时，mysql 客户端默认可能按 latin1 读，注释会变乱码
SET NAMES utf8mb4;
UPDATE material SET status = 2
WHERE code LIKE 'MBULK%' AND code > 'MBULK000198'
  AND code NOT IN ('MBULK016551', 'MBULK016591', 'MBULK016603', 'MBULK016633', 'MBULK016795') -- 12/16 体验时申请过的
  AND status = 1;
