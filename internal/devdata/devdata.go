// Package devdata 写本地开发用的数据：账号、供应商、物料。cmd/seed 和 cmd/demo 共用。
// 都可以重复执行：按唯一键（用户名、编码）存在就更新，不存在就插入。
package devdata

import (
	"context"
	"fmt"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"procurement/internal/model"
	"procurement/internal/repository"
)

// DevPassword 所有开发账号的密码，只用于本地。
const DevPassword = "dev123456"

// KeepExisting 为 true 时只补缺：账号、供应商、物料已经存在就不动（页面上改过的状态、名字、价格都保留）。
// 默认 false = 覆盖成这里写的值，接口测试和演示程序要每次从同样的数据开始。
// compose 的 init 每次 up 都会跑 cmd/seed，它把这个打开（6-1：不然每次重建 app 都会把页面上的改动还原）。
var KeepExisting bool

// Users：八个启用的账号覆盖四个角色和三个审批级别；1 级审批人故意有两个（李四、周八），4-3 测并发审批要用。
// 郑十是第二个申请人，4-2 测"张三能不能看别人的申请"要用。孙九是停用账号，测"停用的用户不能登录"。
func Users() []model.User {
	return []model.User{
		{Username: "admin", RealName: "管理员", Role: model.RoleAdmin},
		{Username: "zhangsan", RealName: "张三", Role: model.RoleRequester},
		{Username: "lisi", RealName: "李四", Role: model.RoleApprover, ApprovalLevel: 1},
		{Username: "zhouba", RealName: "周八", Role: model.RoleApprover, ApprovalLevel: 1},
		{Username: "wangwu", RealName: "王五", Role: model.RoleApprover, ApprovalLevel: 2},
		{Username: "zhaoliu", RealName: "赵六", Role: model.RoleApprover, ApprovalLevel: 3},
		{Username: "chenqi", RealName: "陈七", Role: model.RoleBuyer},
		{Username: "wushi", RealName: "吴十", Role: model.RoleBuyer}, // 第二个采购员：异常成交价扫描要看"谁引入的供应商、谁下的单"
		{Username: "sunjiu", RealName: "孙九", Role: model.RoleRequester, Status: model.UserDisabled},
		{Username: "zhengshi", RealName: "郑十", Role: model.RoleRequester},
		{Username: "caiwu", RealName: "冯会计", Role: model.RoleFinance}, // 6-1：财务，放款
	}
}

// SeedUsers 写入全部开发账号。
func SeedUsers(ctx context.Context, gdb *gorm.DB, password string) error {
	// bcrypt 每次哈希都带随机盐；这里只算一次，8 个账号共用（真实注册时每人各算一次）
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("生成密码哈希: %w", err)
	}
	repo := repository.NewUserRepository(gdb)
	users := Users()
	for i := range users {
		u := &users[i] // 取切片元素的地址，改的是切片里那一个，不是副本
		u.PasswordHash = string(hash)
		if u.Status == 0 { // 没写 Status 的，零值是 0，补成启用
			u.Status = model.UserActive
		}
		if KeepExisting {
			if err := gdb.WithContext(ctx).Clauses(clause.Insert{Modifier: "IGNORE"}).Create(u).Error; err != nil {
				return fmt.Errorf("写入用户 %s: %w", u.Username, err)
			}
			continue
		}
		if err := repo.UpsertByUsername(ctx, u); err != nil {
			return fmt.Errorf("写入用户 %s: %w", u.Username, err)
		}
	}
	return nil
}

// SeedMasterData 写入两家供应商和两个物料：
// 华信电子已准入（启用），陈七引入、管理员审核；明达办公还在待审核，演示"未准入的供应商不能下单"。
func SeedMasterData(ctx context.Context, gdb *gorm.DB) error {
	db := gdb.WithContext(ctx)
	var chenqi, admin model.User
	if err := db.Where("username = ?", "chenqi").First(&chenqi).Error; err != nil {
		return fmt.Errorf("找不到陈七，先写账号: %w", err)
	}
	if err := db.Where("username = ?", "admin").First(&admin).Error; err != nil {
		return fmt.Errorf("找不到管理员: %w", err)
	}

	suppliers := []map[string]any{
		{"code": "S001", "name": "华信电子", "contact_name": "刘经理", "contact_phone": "13800000000",
			"status": model.SupplierActive, "created_by": chenqi.ID, "reviewed_by": admin.ID, "review_note": "营业执照、开票资质齐全"},
		{"code": "S002", "name": "明达办公", "contact_name": "周经理", "contact_phone": "13900000000",
			"status": 1, "created_by": chenqi.ID, "reviewed_by": nil, "review_note": ""},
		// 6-1：再加两家启用的，同一个物料才有几家报价可比
		{"code": "S003", "name": "联创数码", "contact_name": "黄经理", "contact_phone": "13700000000",
			"status": model.SupplierActive, "created_by": chenqi.ID, "reviewed_by": admin.ID, "review_note": "资质齐全"},
		{"code": "S004", "name": "京东企业购", "contact_name": "吴经理", "contact_phone": "13600000000",
			"status": model.SupplierActive, "created_by": chenqi.ID, "reviewed_by": admin.ID, "review_note": "资质齐全"},
	}
	for _, s := range suppliers {
		if err := upsertByCode(db, "supplier", s); err != nil {
			return fmt.Errorf("写入供应商 %s: %w", s["code"], err)
		}
	}

	materials := []map[string]any{
		{"code": "M001", "name": "27 寸显示器", "spec": "2K IPS", "unit": "台", "category": "电脑外设", "ref_price": "1500.00", "status": 1},
		{"code": "M002", "name": "机械键盘", "spec": "87 键", "unit": "个", "category": "电脑外设", "ref_price": "200.00", "status": 1},
	}
	for _, m := range materials {
		if err := upsertByCode(db, "material", m); err != nil {
			return fmt.Errorf("写入物料 %s: %w", m["code"], err)
		}
	}
	if err := seedQuotes(ctx, gdb); err != nil {
		return err
	}
	return seedSupplierUsers(ctx, gdb)
}

// upsertByCode：INSERT ... ON DUPLICATE KEY UPDATE，编码（uk_code）已存在就把其他列更新成这里的值。
func upsertByCode(db *gorm.DB, table string, row map[string]any) error {
	cols := make([]string, 0, len(row))
	for k := range row {
		if k != "code" {
			cols = append(cols, k)
		}
	}
	if KeepExisting {
		return db.Table(table).Clauses(clause.Insert{Modifier: "IGNORE"}).Create(row).Error
	}
	return db.Table(table).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns(cols)}).Create(row).Error
}

// ResetDocuments 清空所有单据表（申请、审批、订单、收货、发票），账号和主数据不动。只给 demo 用。
func ResetDocuments(ctx context.Context, gdb *gorm.DB) error {
	for _, t := range []string{
		"purchase_request", "pr_item", "approval_record",
		"purchase_order", "po_item", "goods_receipt", "gr_item", "invoice", "invoice_item",
	} {
		if err := gdb.WithContext(ctx).Exec("TRUNCATE TABLE " + t).Error; err != nil {
			return fmt.Errorf("清空 %s: %w", t, err)
		}
	}
	return nil
}
