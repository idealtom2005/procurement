-- 6-1：供应商报价、供应商账号、一张申请按供应商拆成几张订单。
-- 新数据卷：MySQL 镜像按文件名顺序执行，001 之后自动执行这个文件。
-- 已有数据卷（t5）不会自动执行，要手动跑一次：
--   Get-Content migrations/002_supplier_quote.sql | docker exec -i t5-mysql-1 mysql -uroot -proot procurement_p1

-- 按 UTF-8 读这个文件里的中文注释：用命令行管道执行时，mysql 客户端默认可能按 latin1 读，注释会变乱码
SET NAMES utf8mb4;

-- 供应商账号：role = 'supplier' 的用户属于哪家供应商，只能维护这家的报价
ALTER TABLE user
  MODIFY COLUMN role VARCHAR(16) NOT NULL COMMENT 'requester 申请人 / approver 审批人 / buyer 采购员 / admin 管理员 / supplier 供应商',
  ADD COLUMN supplier_id BIGINT UNSIGNED NULL COMMENT '供应商账号属于哪家 → supplier.id；其他角色为 NULL' AFTER approval_level;

-- 报价：一家供应商对一个物料一个价格。申请时取各家均价做预估，下单时按物料选供应商、成交价 = 报价
CREATE TABLE supplier_quote (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  supplier_id BIGINT UNSIGNED NOT NULL COMMENT '→ supplier.id',
  material_id BIGINT UNSIGNED NOT NULL COMMENT '→ material.id',
  price       DECIMAL(14,2)   NOT NULL COMMENT '报价（单价）',
  status      TINYINT         NOT NULL DEFAULT 1 COMMENT '1 有效 2 下架（下架的不参与均价、不能被选来下单）',
  created_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_supplier_material (supplier_id, material_id) COMMENT '一家对一个物料只有一个报价，改价就改这一行；最左列顺便满足"我的报价"列表',
  KEY idx_material_status (material_id, status) COMMENT '比价、算均价：某个物料的所有有效报价'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='供应商报价';

-- 一张申请可以按供应商拆成几张订单：唯一索引从"一张申请一张订单"改成"一张申请对一家供应商一张订单"。
-- 待下单（还没选供应商）的 supplier_id 是 0，所以同一张申请仍然只会有一张待下单：消息重复消费的兜底还在
ALTER TABLE purchase_order
  DROP INDEX uk_pr_id,
  ADD UNIQUE KEY uk_pr_supplier (pr_id, supplier_id) COMMENT '一张申请对一家供应商只有一张订单；待下单 supplier_id = 0，也只有一张（重复下单、重复消费的最后一道防线）';

-- 没选最低报价时，采购员写的理由
ALTER TABLE po_item
  ADD COLUMN price_reason VARCHAR(200) NOT NULL DEFAULT '' COMMENT '没选这个物料当前最低报价时的理由' AFTER amount;
