-- 6-1：供应商按物料分批发货、申请人收货不能超过已发、财务放款。
-- 已有数据卷要手动跑一次（002 之后）：
--   Get-Content migrations/003_ship_pay.sql | docker exec -i t5-mysql-1 mysql -uroot -proot procurement_p1

-- 按 UTF-8 读这个文件里的中文注释：用命令行管道执行时，mysql 客户端默认可能按 latin1 读，注释会变乱码
SET NAMES utf8mb4;

ALTER TABLE user
  MODIFY COLUMN role VARCHAR(16) NOT NULL COMMENT 'requester 申请人 / approver 审批人 / buyer 采购员 / admin 管理员 / supplier 供应商 / finance 财务';

-- 每个订单行记四个数：订购 ≥ 已发 ≥ 已收 ≥ 已开票
ALTER TABLE po_item
  ADD COLUMN shipped_qty INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '累计已发货数量（供应商按物料分批发）' AFTER quantity;
-- 以前没有发货这一步：已有数据把"已收"当成"已发"，新约束才成立
UPDATE po_item SET shipped_qty = received_qty WHERE shipped_qty < received_qty;
ALTER TABLE po_item
  DROP CHECK ck_po_item_qty,
  ADD CONSTRAINT ck_po_item_qty CHECK (shipped_qty <= quantity AND received_qty <= shipped_qty AND invoiced_qty <= received_qty);

-- 发货单：供应商每发一次货一张，和收货单对称
CREATE TABLE shipment (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  ship_no    VARCHAR(32)     NOT NULL COMMENT '发货单号，如 SH20261216000001',
  po_id      BIGINT UNSIGNED NOT NULL COMMENT '→ purchase_order.id，一张订单可以分几次发',
  shipper_id BIGINT UNSIGNED NOT NULL COMMENT '点发货的供应商账号 → user.id',
  shipped_at DATETIME(3)     NOT NULL,
  created_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_ship_no (ship_no),
  KEY idx_po (po_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='发货单';

CREATE TABLE shipment_item (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  shipment_id BIGINT UNSIGNED NOT NULL COMMENT '→ shipment.id',
  po_item_id  BIGINT UNSIGNED NOT NULL COMMENT '发的是订单哪一行 → po_item.id',
  quantity    INT UNSIGNED    NOT NULL COMMENT '本次发货数量',
  created_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_shipment (shipment_id),
  KEY idx_po_item (po_item_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='发货明细';

-- 放款：记在发票上（只有匹配通过的能放）
ALTER TABLE invoice
  ADD COLUMN pay_status TINYINT NOT NULL DEFAULT 0 COMMENT '0 未付款 1 已付款' AFTER match_note,
  ADD COLUMN paid_at DATETIME(3) NULL COMMENT '放款时间' AFTER pay_status,
  ADD COLUMN paid_by BIGINT UNSIGNED NULL COMMENT '放款的财务 → user.id' AFTER paid_at,
  ADD KEY idx_match_pay (match_status, pay_status) COMMENT '财务的应付列表：匹配通过、还没付款';
