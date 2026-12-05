-- 采购系统建表（1-1、1-2 设计；阶段三起所有代码按这份表结构写）
--
-- 约定（为什么这样定，见 docs/design.md 第 3 节）：
--   主键      BIGINT UNSIGNED 自增
--   金额      DECIMAL(14,2)，不用 FLOAT / DOUBLE
--   数量      INT UNSIGNED（办公采购按台、个计，不考虑小数）
--   状态      TINYINT，取值写在列注释里，Go 里用常量
--   时间      DATETIME(3)，created_at / updated_at 每张表都有
--   外键      不建物理外键，xx_id 列上建普通索引，关联关系由代码保证
--   删除      不用软删除：主数据（用户、供应商、物料）用 status 停用，单据用状态作废
--
-- 不写 USE：执行时由调用方选库，例如
--   docker exec -i t5-mysql-1 mysql -uroot -proot procurement_p1 < migrations/001_schema.sql

-- ========== 用户和主数据 ==========

CREATE TABLE user (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  username       VARCHAR(32)  NOT NULL COMMENT '登录名',
  password_hash  VARCHAR(100) NOT NULL COMMENT 'bcrypt 哈希，不存明文',
  real_name      VARCHAR(32)  NOT NULL COMMENT '姓名',
  role           VARCHAR(16)  NOT NULL COMMENT 'requester 申请人 / approver 审批人 / buyer 采购员 / admin 管理员',
  approval_level TINYINT      NOT NULL DEFAULT 0 COMMENT '审批级别：0 不审批，1 部门经理，2 财务总监，3 总经理',
  status         TINYINT      NOT NULL DEFAULT 1 COMMENT '1 启用 2 停用',
  created_at     DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at     DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_username (username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户';

CREATE TABLE supplier (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  code          VARCHAR(32)  NOT NULL COMMENT '供应商编码，如 S001',
  name          VARCHAR(100) NOT NULL,
  contact_name  VARCHAR(32)  NOT NULL DEFAULT '',
  contact_phone VARCHAR(20)  NOT NULL DEFAULT '',
  status        TINYINT      NOT NULL DEFAULT 1 COMMENT '准入状态：1 待审核 2 启用 3 驳回 4 停用。只有启用的能被选来下单；停用后历史单据照常显示',
  created_by    BIGINT UNSIGNED NOT NULL COMMENT '引入这家供应商的采购员 → user.id',
  reviewed_by   BIGINT UNSIGNED NULL COMMENT '审核资质的管理员 → user.id，不能和 created_by 是同一个人',
  reviewed_at   DATETIME(3)  NULL,
  review_note   VARCHAR(200) NOT NULL DEFAULT '' COMMENT '审核意见，驳回时写原因',
  created_at    DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_code (code),
  KEY idx_name (name),
  KEY idx_status (status) COMMENT '管理员的待审核列表；下单时只列启用的'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='供应商（新建后要经管理员准入审核）';

CREATE TABLE material (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  code       VARCHAR(32)   NOT NULL COMMENT '物料编码，如 M001',
  name       VARCHAR(100)  NOT NULL,
  spec       VARCHAR(100)  NOT NULL DEFAULT '' COMMENT '规格型号',
  unit       VARCHAR(16)   NOT NULL COMMENT '计量单位：台、个、箱',
  category   VARCHAR(32)   NOT NULL DEFAULT '' COMMENT '分类：电脑外设、办公用品……',
  ref_price  DECIMAL(14,2) NOT NULL DEFAULT 0 COMMENT '参考单价，新建申请时带出默认值',
  status     TINYINT       NOT NULL DEFAULT 1 COMMENT '1 启用 2 停用',
  created_at DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3)   NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_code (code),
  KEY idx_category (category),
  KEY idx_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='物料';

-- ========== 采购申请和审批（4-3 并发审批） ==========

CREATE TABLE purchase_request (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  pr_no         VARCHAR(32)     NOT NULL COMMENT '申请单号，如 PR20261121000001，给人看、对外沟通用',
  title         VARCHAR(100)    NOT NULL,
  reason        VARCHAR(500)    NOT NULL DEFAULT '' COMMENT '申请理由',
  requester_id  BIGINT UNSIGNED NOT NULL COMMENT '申请人 → user.id。申请人不选供应商，供应商由采购员下单时比价决定',
  total_amount  DECIMAL(14,2)   NOT NULL DEFAULT 0 COMMENT '预估总额 = 明细金额之和，决定要审几级',
  expected_date DATE            NULL COMMENT '期望到货日期',
  status        TINYINT         NOT NULL DEFAULT 1 COMMENT '1 草稿 2 审批中 3 已批准 4 已驳回 5 已撤回 6 已下单',
  current_step  TINYINT         NOT NULL DEFAULT 0 COMMENT '审批中时当前是第几步（从 1 开始），冗余字段，省得每次去查审批记录',
  version       INT UNSIGNED    NOT NULL DEFAULT 0 COMMENT '乐观锁版本号：UPDATE ... WHERE id=? AND version=?，每次状态变化 +1',
  submitted_at  DATETIME(3)     NULL,
  created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_pr_no (pr_no),
  KEY idx_requester_created (requester_id, created_at) COMMENT '我的申请：按申请人查、按时间倒序',
  KEY idx_status_created (status, created_at)          COMMENT '采购员看已批准的申请'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='采购申请（PR）';

CREATE TABLE pr_item (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  pr_id       BIGINT UNSIGNED NOT NULL COMMENT '→ purchase_request.id',
  material_id BIGINT UNSIGNED NOT NULL COMMENT '→ material.id',
  quantity    INT UNSIGNED    NOT NULL,
  est_price   DECIMAL(14,2)   NOT NULL COMMENT '预估单价，默认取物料参考价，申请人可改',
  amount      DECIMAL(14,2)   NOT NULL COMMENT 'quantity × est_price',
  remark      VARCHAR(200)    NOT NULL DEFAULT '',
  created_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_pr_material (pr_id, material_id) COMMENT '同一张申请里同一物料只出现一行；最左列 pr_id 顺便满足按单查明细'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='采购申请明细';

CREATE TABLE approval_record (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  pr_id          BIGINT UNSIGNED NOT NULL COMMENT '→ purchase_request.id',
  step_no        TINYINT         NOT NULL COMMENT '第几步，从 1 开始',
  required_level TINYINT         NOT NULL COMMENT '这一步需要的审批级别，同级别的任一审批人都可以审',
  status         TINYINT         NOT NULL DEFAULT 0 COMMENT '0 未轮到 1 待审批 2 通过 3 驳回 4 已关闭（申请被撤回或前面被驳回）',
  approver_id    BIGINT UNSIGNED NULL COMMENT '实际审批人 → user.id，审之前为空',
  comment        VARCHAR(500)    NOT NULL DEFAULT '' COMMENT '审批意见',
  acted_at       DATETIME(3)     NULL,
  created_at     DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at     DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_pr_step (pr_id, step_no),
  KEY idx_level_status (required_level, status) COMMENT '待我审批：WHERE required_level = 我的级别 AND status = 1',
  KEY idx_approver (approver_id)                COMMENT '我审过的'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='审批记录，提交时按金额一次生成所有步骤';

-- ========== 采购订单、收货、发票（3-1 骨架、4-7 防重复） ==========

CREATE TABLE purchase_order (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  po_no        VARCHAR(32)     NOT NULL COMMENT '订单号，如 PO20261121000001',
  pr_id        BIGINT UNSIGNED NOT NULL COMMENT '来源申请 → purchase_request.id',
  supplier_id  BIGINT UNSIGNED NOT NULL COMMENT '采购员比价后选定的供应商 → supplier.id，必须是启用状态；待下单时为 0',
  buyer_id     BIGINT UNSIGNED NOT NULL COMMENT '下单的采购员 → user.id；待下单时为 0',
  total_amount DECIMAL(14,2)   NOT NULL COMMENT '订单总额 = 明细金额之和',
  status       TINYINT         NOT NULL DEFAULT 1 COMMENT '0 待下单（4-8：申请批准后由消费者生成，供应商、价格还没定） 1 待收货 2 部分收货 3 已收齐 4 已完成（发票全部匹配通过） 5 已取消',
  created_at   DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at   DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_po_no (po_no),
  UNIQUE KEY uk_pr_id (pr_id) COMMENT '一张申请只能生成一张订单：重复下单的最后一道防线（4-7 幂等、4-8 消费幂等都靠它）',
  KEY idx_supplier_created (supplier_id, created_at),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='采购订单（PO）';

CREATE TABLE po_item (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  po_id         BIGINT UNSIGNED NOT NULL COMMENT '→ purchase_order.id',
  material_id   BIGINT UNSIGNED NOT NULL COMMENT '→ material.id',
  material_name VARCHAR(100)    NOT NULL COMMENT '下单时的物料名称快照',
  spec          VARCHAR(100)    NOT NULL DEFAULT '' COMMENT '下单时的规格快照',
  unit          VARCHAR(16)     NOT NULL COMMENT '下单时的单位快照',
  quantity      INT UNSIGNED    NOT NULL COMMENT '订购数量',
  unit_price    DECIMAL(14,2)   NOT NULL COMMENT '成交单价：采购员和供应商谈定的价格，订单是合同，价格定死（申请里的 est_price 只是预估）',
  amount        DECIMAL(14,2)   NOT NULL COMMENT 'quantity × unit_price',
  received_qty  INT UNSIGNED    NOT NULL DEFAULT 0 COMMENT '累计已收货数量',
  invoiced_qty  INT UNSIGNED    NOT NULL DEFAULT 0 COMMENT '累计已开票且匹配通过的数量',
  created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_po (po_id),
  KEY idx_material_created (material_id, created_at) COMMENT '查某个物料的历史成交价（P2 助手比价用）',
  CONSTRAINT ck_po_item_qty CHECK (received_qty <= quantity AND invoiced_qty <= received_qty)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='采购订单明细';

CREATE TABLE goods_receipt (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  gr_no       VARCHAR(32)     NOT NULL COMMENT '收货单号，如 GR20261121000001',
  po_id       BIGINT UNSIGNED NOT NULL COMMENT '→ purchase_order.id，一张订单可以分几次到货',
  receiver_id BIGINT UNSIGNED NOT NULL COMMENT '确认收货的人 → user.id，必须是这张单的申请人（采购员不能自己收货）',
  received_at DATETIME(3)     NOT NULL,
  remark      VARCHAR(200)    NOT NULL DEFAULT '',
  created_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_gr_no (gr_no),
  KEY idx_po (po_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='收货单（GR）';

CREATE TABLE gr_item (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  gr_id      BIGINT UNSIGNED NOT NULL COMMENT '→ goods_receipt.id',
  po_item_id BIGINT UNSIGNED NOT NULL COMMENT '收的是订单的哪一行 → po_item.id',
  quantity   INT UNSIGNED    NOT NULL COMMENT '本次实收数量',
  created_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_gr (gr_id),
  KEY idx_po_item (po_item_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='收货明细';

CREATE TABLE invoice (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  invoice_no   VARCHAR(32)     NOT NULL COMMENT '供应商开的发票号码',
  supplier_id  BIGINT UNSIGNED NOT NULL COMMENT '开票的供应商 → supplier.id',
  po_id        BIGINT UNSIGNED NOT NULL COMMENT '对应哪张订单 → purchase_order.id（简化：一张发票只对一张订单）',
  total_amount DECIMAL(14,2)   NOT NULL COMMENT '发票总额（简化：不含税）',
  invoice_date DATE            NOT NULL,
  match_status TINYINT         NOT NULL DEFAULT 1 COMMENT '1 待匹配 2 匹配通过 3 有差异',
  match_note   VARCHAR(500)    NOT NULL DEFAULT '' COMMENT '差异说明，如：显示器 发票数量 20 > 可开票数量 12',
  created_by   BIGINT UNSIGNED NOT NULL COMMENT '录入人 → user.id',
  created_at   DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at   DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_supplier_invoice (supplier_id, invoice_no) COMMENT '同一张发票不能录两次，防止重复付款',
  KEY idx_po (po_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='供应商发票';

CREATE TABLE invoice_item (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  invoice_id BIGINT UNSIGNED NOT NULL COMMENT '→ invoice.id',
  po_item_id BIGINT UNSIGNED NOT NULL COMMENT '开的是订单哪一行 → po_item.id',
  quantity   INT UNSIGNED    NOT NULL,
  unit_price DECIMAL(14,2)   NOT NULL,
  amount     DECIMAL(14,2)   NOT NULL,
  created_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_invoice (invoice_id),
  KEY idx_po_item (po_item_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='发票明细';

-- ========== 本地消息表（4-8） ==========

-- 申请批准时，和"申请改成已批准"在同一个事务里插一行：审批成功，这条消息就一定在；审批回滚，它也一起没了。
-- 投递程序（mq.Relay）按 id 顺序捞 status = 0 的行发到 Kafka，发成功改成 1。
-- 发完、还没改成 1 就挂了，下次会再发一次（至少一次），所以消费者要幂等：生成待下单靠 purchase_order.uk_pr_id。
CREATE TABLE outbox_event (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  topic      VARCHAR(64)     NOT NULL COMMENT 'Kafka topic，如 pr.approved',
  msg_key    VARCHAR(64)     NOT NULL COMMENT 'Kafka 消息的 key（申请 id）：同一个 key 进同一个分区',
  payload    JSON            NOT NULL COMMENT '消息体，如 {"pr_id": 101}',
  status     TINYINT         NOT NULL DEFAULT 0 COMMENT '0 待发送 1 已发送',
  created_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  sent_at    DATETIME(3)     NULL COMMENT '发送成功的时间',
  PRIMARY KEY (id),
  KEY idx_status_id (status, id) COMMENT '投递程序按 id 顺序捞待发送的'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='本地消息表（4-8）';
