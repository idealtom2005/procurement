package devdata

import (
	"context"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"procurement/internal/model"
)

// 异常成交价扫描的演示数据。每个物料：三家供应商每隔 18 天各成交一次，共 5 轮；
// 平时的价格是参考价 × factor，再上下浮动 3% 以内。odd 里写哪一轮、哪一家、价格乘多少。
// 采购员：恒达科技的单都是吴十下的（恒达也是他引入的）；其他供应商（都是陈七引入的）由陈七、吴十轮着下。
type scanCase struct {
	code   string
	factor float64
	hengda bool               // true：第三家用恒达科技；false：用京东
	odd    map[[2]int]float64 // [轮次 0～4, 第几家 0～2] → 倍数
	note   string             // 这几笔里采购员写的理由
}

var scanCases = []scanCase{
	// 键盘一直 600 多，联创最近一次 800 多，另外两家没变：异常，但引入人（陈七）和采购员（吴十）不是同一个人
	{code: "MBULK000015", factor: 1.05, odd: map[[2]int]float64{{4, 1}: 1.33}},
	// 无线 AP、交换机：恒达反复高价，恒达是吴十引入的，单也都是吴十下的：疑似利益关联
	{code: "MBULK000036", factor: 1, hengda: true, odd: map[[2]int]float64{{3, 2}: 1.42, {4, 2}: 1.46}},
	{code: "MBULK000020", factor: 1, hengda: true, odd: map[[2]int]float64{{4, 2}: 1.38}},
	// 墨盒：华信有一笔只有十分之一，像是小数点录错：异常
	{code: "MBULK000031", factor: 1, odd: map[[2]int]float64{{2, 0}: 0.1}},
	// 打印纸：最近两轮三家一起涨了两成多，是行情：应该判成正常
	{code: "MBULK000019", factor: 1, odd: map[[2]int]float64{{3, 0}: 1.23, {3, 1}: 1.22, {3, 2}: 1.24, {4, 0}: 1.25, {4, 1}: 1.24, {4, 2}: 1.23}},
	// 碳粉：京东有一笔贵两成，采购员写了理由：看模型怎么判断
	{code: "MBULK000021", factor: 1, odd: map[[2]int]float64{{3, 2}: 1.21}, note: "客户现场急用，当天送达，含上门更换"},
	// 键鼠套装：一直平稳，不会被挑出来
	{code: "MBULK000040", factor: 1},
}

var scanMaterials = map[string]model.Material{
	"MBULK000015": scanMaterial("联想 机械键盘 1", "104 键 红轴 B331", "个", "电脑外设", 605),
	"MBULK000019": scanMaterial("得力 A3 打印纸 1", "70g 500 张/包 E554", "箱", "办公用品", 292),
	"MBULK000020": scanMaterial("小米 交换机 1", "WiFi6 AX3000 U835", "台", "网络设备", 708),
	"MBULK000021": scanMaterial("兄弟 碳粉 1", "适用 M1136 D879", "个", "打印耗材", 393),
	"MBULK000031": scanMaterial("惠普 墨盒 1", "黑色 标准容量 I115", "个", "打印耗材", 359),
	"MBULK000036": scanMaterial("H3C 无线 AP 1", "千兆 8 口 A828", "台", "网络设备", 479),
	"MBULK000040": scanMaterial("联想 键鼠套装 1", "蓝牙 静音 J751", "个", "电脑外设", 635),
}

func scanMaterial(name, spec, unit, category string, price int64) model.Material {
	return model.Material{Name: name, Spec: spec, Unit: unit, Category: category, RefPrice: decimal.NewFromInt(price), Status: 1}
}

// SeedPriceScan 造上面这些成交，单据走完整个流程（申请、审批、下单、发货、收货、开票、放款）。只造一次（有 DEMO- 开头的发票就跳过）。
// 顺便造一家供应商：恒达科技，吴十引入、管理员审核，账号 hengda（密码同其他开发账号）。
func SeedPriceScan(ctx context.Context, gdb *gorm.DB) error {
	db := gdb.WithContext(ctx)
	var n int64
	if err := db.Model(&model.Invoice{}).Where("invoice_no LIKE ?", "DEMO-%").Count(&n).Error; err != nil || n > 0 {
		return err
	}
	var us []model.User
	names := []string{"zhangsan", "lisi", "chenqi", "wushi", "admin", "caiwu", "huaxin", "lianchuang", "jingdong"}
	if err := db.Where("username IN ?", names).Find(&us).Error; err != nil {
		return err
	}
	uid := map[string]uint64{}
	for _, u := range us {
		uid[u.Username] = u.ID
	}
	if len(uid) != len(names) {
		return fmt.Errorf("价格演示数据要 %d 个账号，只找到 %d 个", len(names), len(uid))
	}
	introAt := time.Now().AddDate(0, 0, -95)
	reviewAt, reviewer := introAt.Add(26*time.Hour), uid["admin"]
	hengda := model.Supplier{Code: "S005", Name: "恒达科技", ContactName: "孟经理", ContactPhone: "13500000000", Status: model.SupplierActive,
		CreatedBy: uid["wushi"], ReviewedBy: &reviewer, ReviewedAt: &reviewAt, ReviewNote: "资质齐全", CreatedAt: introAt}
	if err := db.Where("code = ?", hengda.Code).FirstOrCreate(&hengda).Error; err != nil {
		return fmt.Errorf("写入恒达科技: %w", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(DevPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	account := model.User{Username: "hengda", PasswordHash: string(hash), RealName: "恒达科技-孟经理", Role: model.RoleSupplier,
		SupplierID: &hengda.ID, Status: model.UserActive}
	if err := db.Where("username = ?", account.Username).FirstOrCreate(&account).Error; err != nil {
		return fmt.Errorf("写入恒达科技的账号: %w", err)
	}
	var sups []model.Supplier
	if err := db.Where("code IN ?", []string{"S001", "S003", "S004"}).Order("code").Find(&sups).Error; err != nil {
		return err
	}
	if len(sups) != 3 {
		return fmt.Errorf("价格演示数据要三家供应商，只找到 %d 家", len(sups))
	}
	shippers := []uint64{uid["huaxin"], uid["lianchuang"], uid["jingdong"]}

	seq := 0
	return db.Transaction(func(tx *gorm.DB) error {
		for ci, c := range scanCases {
			var m model.Material
			fresh := scanMaterials[c.code]
			fresh.Code = c.code
			// 本机库里有（cmd/bulkmaterial 造的）就用它的；全新的库里没有，就按下面这份建
			if err := tx.Where("code = ?", c.code).Attrs(fresh).FirstOrCreate(&m).Error; err != nil {
				return fmt.Errorf("物料 %s: %w", c.code, err)
			}
			for round := range 5 {
				for si, sup := range sups {
					seq++
					shipper, buyer := shippers[si], uid["chenqi"]
					if (round+si)%2 == 1 {
						buyer = uid["wushi"]
					}
					if si == 2 && c.hengda {
						sup, shipper, buyer = hengda, account.ID, uid["wushi"]
					}
					at := time.Now().AddDate(0, 0, -(80 - round*18)).Add(-time.Duration(ci*3+si) * time.Hour).Truncate(time.Minute)
					jitter := float64((ci*5+round*4+si*3)%7-3) / 100 // -3%～+3%，固定算出来的，不用随机数
					mul, odd := c.odd[[2]int{round, si}]
					if !odd {
						mul = 1
					}
					price := m.RefPrice.Mul(decimal.NewFromFloat(c.factor * mul * (1 + jitter))).Round(2)
					note := ""
					if odd {
						note = c.note
					}
					d := deal{seq: seq, title: m.Name + "补货", at: at, material: m, qty: uint32(3 + (round+si)%5), price: price, note: note,
						supplier: sup.ID, shipper: shipper, requester: uid["zhangsan"], approver: uid["lisi"], buyer: buyer, payer: uid["caiwu"]}
					if err := d.create(tx); err != nil {
						return fmt.Errorf("价格演示数据: %w", err)
					}
				}
			}
		}
		return nil
	})
}

// deal 一笔走完全流程的成交。
type deal struct {
	seq                                                  int
	title, note                                          string
	at                                                   time.Time
	material                                             model.Material
	qty                                                  uint32
	price                                                decimal.Decimal
	supplier, shipper, requester, approver, buyer, payer uint64
}

func (d deal) create(tx *gorm.DB) error {
	amount := d.price.Mul(decimal.NewFromInt(int64(d.qty)))
	no := func(prefix string, t time.Time) string {
		return fmt.Sprintf("%s%sD%03d", prefix, t.Format("20060102150405"), d.seq)
	}
	pr := &model.PurchaseRequest{PRNo: no("PR", d.at), Title: d.title, RequesterID: d.requester, TotalAmount: amount,
		Status: model.PROrdered, CurrentStep: 1, Version: 3, SubmittedAt: &d.at, CreatedAt: d.at, UpdatedAt: d.at,
		Items: []model.PRItem{{MaterialID: d.material.ID, Quantity: d.qty, EstPrice: d.price, Amount: amount}},
		Approvals: []model.ApprovalRecord{{StepNo: 1, RequiredLevel: 1, Status: model.ApprovalPassed, ApproverID: &d.approver,
			Comment: "同意", ActedAt: &d.at, CreatedAt: d.at, UpdatedAt: d.at}}}
	if err := tx.Create(pr).Error; err != nil {
		return err
	}
	po := &model.PurchaseOrder{PONo: no("PO", d.at), PRID: pr.ID, SupplierID: d.supplier, BuyerID: d.buyer, TotalAmount: amount,
		Status: model.POCompleted, CreatedAt: d.at, UpdatedAt: d.at,
		Items: []model.POItem{{MaterialID: d.material.ID, MaterialName: d.material.Name, Spec: d.material.Spec, Unit: d.material.Unit,
			Quantity: d.qty, ShippedQty: d.qty, ReceivedQty: d.qty, InvoicedQty: d.qty, UnitPrice: d.price, Amount: amount, PriceReason: d.note,
			CreatedAt: d.at, UpdatedAt: d.at}}}
	if err := tx.Create(po).Error; err != nil {
		return err
	}
	item := po.Items[0].ID
	shipAt, recvAt, invAt, payAt := d.at.Add(24*time.Hour), d.at.Add(48*time.Hour), d.at.Add(72*time.Hour), d.at.Add(96*time.Hour)
	for _, doc := range []any{
		&model.Shipment{ShipNo: no("SH", shipAt), POID: po.ID, ShipperID: d.shipper, ShippedAt: shipAt,
			Items: []model.ShipmentItem{{POItemID: item, Quantity: d.qty}}},
		&model.GoodsReceipt{GRNo: no("GR", recvAt), POID: po.ID, ReceiverID: d.requester, ReceivedAt: recvAt,
			Items: []model.GRItem{{POItemID: item, Quantity: d.qty}}},
		&model.Invoice{InvoiceNo: fmt.Sprintf("DEMO-%d", po.ID), SupplierID: d.supplier, POID: po.ID, TotalAmount: amount, InvoiceDate: invAt,
			MatchStatus: model.MatchPassed, PayStatus: model.Paid, PaidAt: &payAt, PaidBy: &d.payer, CreatedBy: d.shipper, CreatedAt: invAt, UpdatedAt: invAt,
			Items: []model.InvoiceItem{{POItemID: item, Quantity: d.qty, UnitPrice: d.price, Amount: amount}}},
	} {
		if err := tx.Create(doc).Error; err != nil {
			return err
		}
	}
	return nil
}
