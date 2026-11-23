-- P1-1 验证：用一个例子把数据从申请走到发票，再故意做几件不该成功的事，看表结构能不能拦住。
-- 只是验证设计，P1-2 起数据由程序写入。可以重复执行（开头会清空所有表）。
-- 运行（--force：某条报错后继续执行后面的语句）：
--   docker exec -i t5-mysql-1 mysql -uroot -proot --table --force procurement_p1 < docs/p1-1_demo.sql

SET FOREIGN_KEY_CHECKS = 0;
TRUNCATE user; TRUNCATE supplier; TRUNCATE material;
TRUNCATE purchase_request; TRUNCATE pr_item; TRUNCATE approval_record;
TRUNCATE purchase_order; TRUNCATE po_item; TRUNCATE goods_receipt; TRUNCATE gr_item;
TRUNCATE invoice; TRUNCATE invoice_item;
SET FOREIGN_KEY_CHECKS = 1;

-- ---------- 主数据 ----------
INSERT INTO user (id, username, password_hash, real_name, role, approval_level) VALUES
  (1, 'zhangsan', 'x', '张三', 'requester', 0),
  (2, 'lisi',     'x', '李四', 'approver',  1),   -- 部门经理
  (3, 'wangwu',   'x', '王五', 'approver',  2),   -- 财务总监
  (4, 'zhaoliu',  'x', '赵六', 'approver',  3),   -- 总经理
  (5, 'chenqi',   'x', '陈七', 'buyer',     0),
  (6, 'admin',    'x', '管理员', 'admin',   0);

-- 采购员陈七（5）引入华信电子，管理员（6）审核通过 → 启用（2）
INSERT INTO supplier (id, code, name, contact_name, contact_phone, status, created_by, reviewed_by, reviewed_at, review_note) VALUES
  (1, 'S001', '华信电子', '刘经理', '13800000000', 2, 5, 6, NOW(3), '营业执照、开票资质齐全');

INSERT INTO material (id, code, name, spec, unit, category, ref_price) VALUES
  (1, 'M001', '27 寸显示器', '2K IPS', '台', '电脑外设', 1500.00),
  (2, 'M002', '机械键盘',   '87 键',  '个', '电脑外设',  200.00);

-- ---------- 1. 张三提交申请：20 台显示器 + 20 个键盘，共 34000 ----------
-- 34000 在 1 万到 5 万之间 → 要审 2 级：部门经理、财务总监
-- 申请人不选供应商，只写物料、数量、预估价
INSERT INTO purchase_request (id, pr_no, title, requester_id, total_amount, status, current_step, version, submitted_at)
VALUES (1, 'PR20261121000001', '研发部新员工显示器和键盘', 1, 34000.00, 2, 1, 1, NOW(3));
INSERT INTO pr_item (pr_id, material_id, quantity, est_price, amount) VALUES
  (1, 1, 20, 1500.00, 30000.00),
  (1, 2, 20,  200.00,  4000.00);
INSERT INTO approval_record (pr_id, step_no, required_level, status) VALUES
  (1, 1, 1, 1),   -- 第 1 步：部门经理，待审批
  (1, 2, 2, 0);   -- 第 2 步：财务总监，未轮到

SELECT '1. 提交后：李四（1 级）的待审批列表' AS step;
SELECT ar.pr_id, pr.pr_no, pr.total_amount, ar.step_no, ar.required_level
FROM approval_record ar JOIN purchase_request pr ON pr.id = ar.pr_id
WHERE ar.required_level = 1 AND ar.status = 1;

-- ---------- 2. 两级审批通过 ----------
UPDATE approval_record SET status = 2, approver_id = 2, comment = '同意', acted_at = NOW(3) WHERE pr_id = 1 AND step_no = 1;
UPDATE approval_record SET status = 1 WHERE pr_id = 1 AND step_no = 2;
UPDATE purchase_request SET current_step = 2, version = version + 1 WHERE id = 1 AND version = 1;
UPDATE approval_record SET status = 2, approver_id = 3, comment = '同意', acted_at = NOW(3) WHERE pr_id = 1 AND step_no = 2;
UPDATE purchase_request SET status = 3, version = version + 1 WHERE id = 1 AND version = 2;

-- ---------- 3. 采购员陈七比价后选定华信电子（启用状态）下单；成交价、名称做快照 ----------
INSERT INTO purchase_order (id, po_no, pr_id, supplier_id, buyer_id, total_amount, status)
VALUES (1, 'PO20261121000001', 1, 1, 5, 34000.00, 1);
-- 清空过表，自增从 1 开始：显示器这行 po_item.id = 1，键盘 = 2
INSERT INTO po_item (po_id, material_id, material_name, spec, unit, quantity, unit_price, amount)
SELECT 1, m.id, m.name, m.spec, m.unit, pi.quantity, pi.est_price, pi.amount
FROM pr_item pi JOIN material m ON m.id = pi.material_id WHERE pi.pr_id = 1 ORDER BY pi.id;
UPDATE purchase_request SET status = 6, version = version + 1 WHERE id = 1 AND version = 3;

-- ---------- 4. 第一次到货：显示器 12 台、键盘 20 个 ----------
-- 收货由申请人张三（1）确认，不是采购员
INSERT INTO goods_receipt (id, gr_no, po_id, receiver_id, received_at) VALUES (1, 'GR20261125000001', 1, 1, '2026-11-25 10:00:00');
INSERT INTO gr_item (gr_id, po_item_id, quantity) VALUES (1, 1, 12), (1, 2, 20);
UPDATE po_item SET received_qty = received_qty + 12 WHERE id = 1 AND received_qty + 12 <= quantity;
UPDATE po_item SET received_qty = received_qty + 20 WHERE id = 2 AND received_qty + 20 <= quantity;
UPDATE purchase_order SET status = 2 WHERE id = 1;

-- ---------- 5. 供应商按已到的货开票 22000，三单匹配通过 ----------
INSERT INTO invoice (id, invoice_no, supplier_id, po_id, total_amount, invoice_date, match_status, created_by)
VALUES (1, 'INV-88001', 1, 1, 22000.00, '2026-11-26', 2, 5);
INSERT INTO invoice_item (invoice_id, po_item_id, quantity, unit_price, amount) VALUES
  (1, 1, 12, 1500.00, 18000.00),
  (1, 2, 20,  200.00,  4000.00);
UPDATE po_item SET invoiced_qty = invoiced_qty + 12 WHERE id = 1;
UPDATE po_item SET invoiced_qty = invoiced_qty + 20 WHERE id = 2;

SELECT '5. 三单对照：每一行订单 订了多少 / 收了多少 / 开票多少' AS step;
SELECT poi.material_name AS 物料,
       poi.quantity      AS 订购,
       poi.unit_price    AS 订单单价,
       (SELECT COALESCE(SUM(gi.quantity), 0) FROM gr_item gi WHERE gi.po_item_id = poi.id) AS 收货单合计,
       poi.received_qty  AS 已收,
       (SELECT COALESCE(SUM(ii.quantity), 0) FROM invoice_item ii WHERE ii.po_item_id = poi.id) AS 发票合计,
       poi.invoiced_qty  AS 已开票
FROM po_item poi WHERE poi.po_id = 1;

SELECT '5. 申请和订单的最终状态' AS step;
SELECT pr.pr_no, pr.status AS pr_status, pr.version, po.po_no, po.status AS po_status
FROM purchase_request pr JOIN purchase_order po ON po.pr_id = pr.id;

-- ---------- 6. 故意做错，看哪一层拦住 ----------
SELECT '6a. 同一张申请再生成一张订单（重复下单）→ 期望被 uk_pr_id 拦住' AS step;
INSERT INTO purchase_order (po_no, pr_id, supplier_id, buyer_id, total_amount) VALUES ('PO20261121000002', 1, 1, 5, 34000.00);

SELECT '6b. 同一张发票再录一次（重复付款风险）→ 期望被 uk_supplier_invoice 拦住' AS step;
INSERT INTO invoice (invoice_no, supplier_id, po_id, total_amount, invoice_date, created_by) VALUES ('INV-88001', 1, 1, 22000.00, '2026-11-26', 5);

SELECT '6c. 显示器再收 10 台（12 + 10 > 订购 20）→ 条件更新，改到 0 行' AS step;
UPDATE po_item SET received_qty = received_qty + 10 WHERE id = 1 AND received_qty + 10 <= quantity;
SELECT ROW_COUNT() AS affected_rows;

SELECT '6d. 绕过条件直接写 25（代码有 bug 的情况）→ 期望被 CHECK 约束拦住' AS step;
UPDATE po_item SET received_qty = 25 WHERE id = 1;

SELECT '6e. 拿旧版本号 version=1 去改申请单（P1-4 乐观锁预告）→ 改到 0 行' AS step;
UPDATE purchase_request SET status = 4, version = version + 1 WHERE id = 1 AND version = 1;
SELECT ROW_COUNT() AS affected_rows;
