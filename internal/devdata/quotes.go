package devdata

// 6-1：供应商报价、供应商账号、历史成交（让"比价""历史成交价""待收款"一打开就有数据）。

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"procurement/internal/model"
)

// QuotedCodes 采购目录：启用、有报价、能申请的物料（约 200 个，6 个分类都有）。
// M001 显示器、M002 键盘，加上批量造的前 198 个，再加 12/16 在浏览器里体验时申请过的 5 个（不然那几张单下不了）。
// 其余 10 万个批量物料（4-5、4-9 实验造的）在 migrations/004_trim_catalog.sql 里停用：历史单据照常显示，但搜不到、不能申请。
func QuotedCodes() []string {
	codes := []string{"M001", "M002"}
	for i := 1; i <= 198; i++ {
		codes = append(codes, fmt.Sprintf("MBULK%06d", i))
	}
	return append(codes, demoCodes...)
}

var demoCodes = []string{"MBULK016551", "MBULK016591", "MBULK016603", "MBULK016633", "MBULK016795"}

// 三家启用的供应商和它们的账号（密码同其他开发账号）
var supplierUsers = []struct{ code, username, realName string }{
	{"S001", "huaxin", "华信电子-刘经理"},
	{"S003", "lianchuang", "联创数码-黄经理"},
	{"S004", "jingdong", "京东企业购-吴经理"},
}

// 显示器、键盘的报价写死（接口测试按华信 1450 算）；其他物料按参考价上下浮动，有的供应商不报，但每个至少 2 家
var fixedQuotes = map[string][3]string{
	"M001": {"1450", "1480", "1520"},
	"M002": {"200", "190", "210"},
}

// seedQuotes 只插入还没有的报价（INSERT IGNORE），供应商在页面上改过的价格不会被重新 seed 覆盖。
func seedQuotes(ctx context.Context, gdb *gorm.DB) error {
	db := gdb.WithContext(ctx)
	var mats []model.Material
	if err := db.Where("code IN ?", QuotedCodes()).Order("id").Find(&mats).Error; err != nil {
		return err
	}
	for si, su := range supplierUsers {
		var sup model.Supplier
		if err := db.Where("code = ?", su.code).First(&sup).Error; err != nil {
			return fmt.Errorf("找不到供应商 %s: %w", su.code, err)
		}
		for i, m := range mats {
			var price decimal.Decimal
			if f, ok := fixedQuotes[m.Code]; ok {
				price = decimal.RequireFromString(f[si])
			} else {
				if (si == 1 && i%5 == 4) || (si == 2 && i%4 == 3 && i%5 != 4) { // 两家不会同时不报：每个物料至少 2 家
					continue // 不是每家都报所有物料
				}
				factor := 90 + (i*7+si*13)%21 // 参考价的 90%～110%
				price = m.RefPrice.Mul(decimal.NewFromInt(int64(factor))).Div(decimal.NewFromInt(100)).Round(2)
			}
			q := model.Quote{SupplierID: sup.ID, MaterialID: m.ID, Price: price, Status: model.QuoteActive}
			if err := db.Clauses(clause.Insert{Modifier: "IGNORE"}).Create(&q).Error; err != nil {
				return fmt.Errorf("写入报价: %w", err)
			}
		}
	}
	return nil
}

// seedSupplierUsers 每家启用的供应商一个账号。
func seedSupplierUsers(ctx context.Context, gdb *gorm.DB) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(DevPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	db := gdb.WithContext(ctx)
	for _, su := range supplierUsers {
		var sup model.Supplier
		if err := db.Where("code = ?", su.code).First(&sup).Error; err != nil {
			return err
		}
		u := model.User{Username: su.username, PasswordHash: string(hash), RealName: su.realName,
			Role: model.RoleSupplier, SupplierID: &sup.ID, Status: model.UserActive}
		var c clause.Expression = clause.OnConflict{
			DoUpdates: clause.AssignmentColumns([]string{"password_hash", "real_name", "role", "supplier_id", "status"}),
		}
		if KeepExisting {
			c = clause.Insert{Modifier: "IGNORE"}
		}
		err := db.Clauses(c).Create(&u).Error
		if err != nil {
			return fmt.Errorf("写入供应商账号 %s: %w", su.username, err)
		}
	}
	return nil
}

// SeedHistory 造 15 张走完或走到一半的采购单，让历史成交价、供应商的待办、财务的应付都有数据。只造一次（有【历史】开头的申请就跳过）。
//   - 第 0～11 张：已完成（发货、收货、开票、匹配通过都走完），前 8 张已放款，后 4 张等财务放款；
//     其中几张一张申请拆给两家供应商；成交价在当时报价上下浮动，历史成交价才有高有低
//   - 第 12、13 张：刚下单，等供应商发货
//   - 第 14 张：已收货，等供应商开票
func SeedHistory(ctx context.Context, gdb *gorm.DB) error {
	db := gdb.WithContext(ctx)
	var n int64
	if err := db.Model(&model.PurchaseRequest{}).Where("title LIKE ?", "【历史】%").Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	ids := func(usernames ...string) (map[string]uint64, error) {
		var us []model.User
		if err := db.Where("username IN ?", usernames).Find(&us).Error; err != nil {
			return nil, err
		}
		m := map[string]uint64{}
		for _, u := range us {
			m[u.Username] = u.ID
		}
		return m, nil
	}
	uid, err := ids("zhangsan", "zhengshi", "lisi", "chenqi", "caiwu", "huaxin", "lianchuang", "jingdong")
	if err != nil {
		return err
	}
	var sups []model.Supplier
	if err := db.Where("code IN ?", []string{"S001", "S003", "S004"}).Order("code").Find(&sups).Error; err != nil {
		return err
	}
	shipper := map[uint64]uint64{sups[0].ID: uid["huaxin"], sups[1].ID: uid["lianchuang"], sups[2].ID: uid["jingdong"]}
	var mats []model.Material
	if err := db.Where("code IN ?", QuotedCodes()[:8]).Order("id").Find(&mats).Error; err != nil {
		return err
	}
	quote := func(sid, mid uint64) (decimal.Decimal, bool) {
		var q model.Quote
		err := db.Where("supplier_id = ? AND material_id = ? AND status = 1", sid, mid).First(&q).Error
		return q.Price, err == nil
	}
	no := func(prefix string, t time.Time) string {
		return fmt.Sprintf("%s%s%04d", prefix, t.Format("20060102150405"), rand.IntN(10000))
	}
	titles := []string{"研发部显示器补充", "行政部办公用品", "新员工入职配置", "会议室耗材", "财务部打印纸", "市场部活动物料",
		"测试部外设", "人事部文具", "研发部键盘更换", "前台用品补货", "运维部配件", "季度办公用品", "新人显示器", "仓库标签纸", "年会物料"}

	return db.Transaction(func(tx *gorm.DB) error {
		for k := 0; k < 15; k++ {
			at := time.Now().AddDate(0, 0, -(70 - k*4)).Truncate(time.Minute)
			requester := uid["zhangsan"]
			if k%3 == 2 {
				requester = uid["zhengshi"]
			}
			// 每张 1～2 个物料；偶数张两个物料，分给两家供应商（拆单）
			picks := []int{k % len(mats)}
			if k%2 == 0 {
				picks = append(picks, (k+3)%len(mats))
			}
			pr := &model.PurchaseRequest{PRNo: no("PR", at), Title: "【历史】" + titles[k], RequesterID: requester,
				Status: model.PROrdered, CurrentStep: 1, Version: 3, SubmittedAt: &at, CreatedAt: at, UpdatedAt: at}
			type line struct {
				m     model.Material
				qty   uint32
				sup   uint64
				price decimal.Decimal
			}
			var lines []line
			for j, p := range picks {
				m := mats[p]
				qty := uint32(2 + (k+j)%6)
				if m.RefPrice.GreaterThan(decimal.NewFromInt(1000)) {
					qty = uint32(1 + (k+j)%3) // 贵的买少一点
				}
				sup := sups[(k+j)%len(sups)].ID
				price, ok := quote(sup, m.ID)
				if !ok { // 这家不报这个物料，换华信
					sup = sups[0].ID
					price, _ = quote(sup, m.ID)
				}
				// 当时的成交价：在现在报价的 94%～106% 之间
				price = price.Mul(decimal.NewFromInt(int64(94 + (k*5+j*3)%13))).Div(decimal.NewFromInt(100)).Round(2)
				amount := price.Mul(decimal.NewFromInt(int64(qty)))
				lines = append(lines, line{m, qty, sup, price})
				pr.Items = append(pr.Items, model.PRItem{MaterialID: m.ID, Quantity: qty, EstPrice: price, Amount: amount})
				pr.TotalAmount = pr.TotalAmount.Add(amount)
			}
			approver := uid["lisi"]
			pr.Approvals = []model.ApprovalRecord{{StepNo: 1, RequiredLevel: 1, Status: model.ApprovalPassed, ApproverID: &approver,
				Comment: "同意", ActedAt: &at, CreatedAt: at, UpdatedAt: at}}
			if err := tx.Create(pr).Error; err != nil {
				return fmt.Errorf("历史申请: %w", err)
			}

			// 按供应商拆单
			bySup := map[uint64][]line{}
			var supOrder []uint64
			for _, l := range lines {
				if _, ok := bySup[l.sup]; !ok {
					supOrder = append(supOrder, l.sup)
				}
				bySup[l.sup] = append(bySup[l.sup], l)
			}
			stage := "done"
			switch k {
			case 12, 13:
				stage = "ordered"
			case 14:
				stage = "received"
			}
			for _, sid := range supOrder {
				po := &model.PurchaseOrder{PONo: no("PO", at), PRID: pr.ID, SupplierID: sid, BuyerID: uid["chenqi"],
					Status: model.POCompleted, CreatedAt: at, UpdatedAt: at}
				for _, l := range bySup[sid] {
					it := model.POItem{MaterialID: l.m.ID, MaterialName: l.m.Name, Spec: l.m.Spec, Unit: l.m.Unit,
						Quantity: l.qty, UnitPrice: l.price, Amount: l.price.Mul(decimal.NewFromInt(int64(l.qty))),
						CreatedAt: at, UpdatedAt: at}
					switch stage {
					case "done":
						it.ShippedQty, it.ReceivedQty, it.InvoicedQty = l.qty, l.qty, l.qty
					case "received":
						it.ShippedQty, it.ReceivedQty = l.qty, l.qty
					}
					po.Items = append(po.Items, it)
					po.TotalAmount = po.TotalAmount.Add(it.Amount)
				}
				switch stage {
				case "ordered":
					po.Status = model.POWaiting
				case "received":
					po.Status = model.POReceived
				}
				if err := tx.Create(po).Error; err != nil {
					return fmt.Errorf("历史订单: %w", err)
				}
				if stage == "ordered" {
					continue
				}
				shipAt, recvAt, invAt := at.Add(24*time.Hour), at.Add(72*time.Hour), at.Add(96*time.Hour)
				sh := &model.Shipment{ShipNo: no("SH", shipAt), POID: po.ID, ShipperID: shipper[sid], ShippedAt: shipAt}
				gr := &model.GoodsReceipt{GRNo: no("GR", recvAt), POID: po.ID, ReceiverID: requester, ReceivedAt: recvAt}
				for _, it := range po.Items {
					sh.Items = append(sh.Items, model.ShipmentItem{POItemID: it.ID, Quantity: it.Quantity})
					gr.Items = append(gr.Items, model.GRItem{POItemID: it.ID, Quantity: it.Quantity})
				}
				if err := tx.Create(sh).Error; err != nil {
					return err
				}
				if err := tx.Create(gr).Error; err != nil {
					return err
				}
				if stage != "done" {
					continue
				}
				inv := &model.Invoice{InvoiceNo: fmt.Sprintf("HIS-%d-%d", pr.ID, sid), SupplierID: sid, POID: po.ID,
					TotalAmount: po.TotalAmount, InvoiceDate: invAt, MatchStatus: model.MatchPassed, CreatedBy: shipper[sid],
					CreatedAt: invAt, UpdatedAt: invAt}
				if k < 8 { // 前 8 张已放款
					payAt, payer := invAt.Add(48*time.Hour), uid["caiwu"]
					inv.PayStatus, inv.PaidAt, inv.PaidBy = model.Paid, &payAt, &payer
				}
				for _, it := range po.Items {
					inv.Items = append(inv.Items, model.InvoiceItem{POItemID: it.ID, Quantity: it.Quantity, UnitPrice: it.UnitPrice, Amount: it.Amount})
				}
				if err := tx.Create(inv).Error; err != nil {
					return fmt.Errorf("历史发票: %w", err)
				}
			}
		}
		return nil
	})
}
