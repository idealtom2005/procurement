-- 异常成交价扫描：审批人、管理员点"扫描"，程序挑出偏离大的成交，DeepSeek 自己查数据调研、判断是不是异常，结论和依据存在这里。
-- 已有数据卷要手动跑一次（004 之后）：
--   Get-Content migrations/005_price_scan.sql | docker exec -i t5-mysql-1 mysql -uroot -proot procurement_p1

-- 按 UTF-8 读这个文件里的中文注释：用命令行管道执行时，mysql 客户端默认可能按 latin1 读，注释会变乱码
SET NAMES utf8mb4;

CREATE TABLE price_scan (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  created_by        BIGINT UNSIGNED NOT NULL COMMENT '点扫描的人 → user.id',
  model             VARCHAR(64)     NOT NULL COMMENT '用哪个模型判断的',
  days              INT UNSIGNED    NOT NULL COMMENT '扫了最近多少天的成交',
  deal_count        INT UNSIGNED    NOT NULL COMMENT '看了多少笔成交',
  material_count    INT UNSIGNED    NOT NULL COMMENT '涉及多少个物料',
  candidate_count   INT UNSIGNED    NOT NULL COMMENT '价格偏离大、交给模型判断的笔数',
  skipped_count     INT UNSIGNED    NOT NULL DEFAULT 0 COMMENT '一次扫不完、这次没交给模型的笔数（先扫偏离最大的）',
  prompt_tokens     INT UNSIGNED    NOT NULL DEFAULT 0,
  completion_tokens INT UNSIGNED    NOT NULL DEFAULT 0,
  duration_ms       INT UNSIGNED    NOT NULL DEFAULT 0,
  created_at        DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '开始扫描的时间',
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='异常成交价扫描：扫一次一行';

CREATE TABLE price_anomaly (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  scan_id        BIGINT UNSIGNED NOT NULL COMMENT '→ price_scan.id',
  po_item_id     BIGINT UNSIGNED NOT NULL COMMENT '哪一笔成交 → po_item.id',
  baseline_price DECIMAL(14,2)   NOT NULL COMMENT '参照价：同一物料其他成交的中位数（程序算的）',
  peer_price     DECIMAL(14,2)   NULL COMMENT '同期参照价：前后 30 天内其他供应商成交的中位数；没有就是 NULL',
  deviation_pct  DECIMAL(9,1)    NOT NULL COMMENT '比参照价高（正）或低（负）百分之几（程序算的）',
  verdict        TINYINT         NOT NULL COMMENT '1 异常 2 正常（有合理解释） 3 模型没给出结论，要人看',
  level          TINYINT         NOT NULL DEFAULT 0 COMMENT '异常的风险：1 低 2 中 3 高；不是异常为 0',
  reason         VARCHAR(500)    NOT NULL DEFAULT '' COMMENT '模型的结论',
  evidence       JSON            NOT NULL COMMENT '依据，一条一条：[{source 查了什么, text 说明, verified 里面的数字在查询结果里找得到}]',
  steps          JSON            NOT NULL COMMENT '调研过程：模型依次查了什么',
  created_at     DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_scan_item (scan_id, po_item_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='异常成交价扫描结果：交给模型判断过的每一笔';
