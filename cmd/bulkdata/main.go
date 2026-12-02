// bulkdata 是 4-5 的造数据工具：造 10 万张采购申请和它们的审批记录，用来复现"数据多了列表变慢"。
//
//	go run ./cmd/bulkdata          // 造数据（已经造过就跳过）
//	go run ./cmd/bulkdata -delete  // 只删掉它造的数据
//
// 只新增，不清空已有数据：造的单号都以 PRBULK 开头，造的申请人用户名是 bulk001…bulk200。
// 分布：张三 2000 张，其余 98000 张分给 200 个申请人；时间铺在过去两年；
// 大部分是历史单（已下单 80%），审批中只有 1%（待审批的单任何时候都不多）。
// 注意：cmd/demo 会清空单据表，跑了它这 10 万张单也没了。
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"

	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/logger"
	"procurement/internal/model"
)

const (
	total      = 100000
	zhangsanN  = 2000
	requesters = 200
	batch      = 1000 // 一条 INSERT 写 1000 行：一次网络往返、一次提交，比一行一条省得多
)

func main() {
	del := flag.Bool("delete", false, "只删除 bulkdata 造的数据")
	flag.Parse()
	if err := run(*del); err != nil {
		slog.Error("bulkdata 失败", "err", err)
		os.Exit(1)
	}
}

func run(del bool) error {
	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
	}
	cfg.MySQL.SQLLog = false // 10 万行的 INSERT 不打日志
	log, err := logger.New(cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		return err
	}
	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	ctx := context.Background()
	g := gdb.WithContext(ctx)

	if del {
		// 先删审批记录（它引用申请单），再删申请单和造的用户
		steps := []string{
			"DELETE ar FROM approval_record ar JOIN purchase_request pr ON pr.id = ar.pr_id WHERE pr.pr_no LIKE 'PRBULK%'",
			"DELETE FROM purchase_request WHERE pr_no LIKE 'PRBULK%'",
			"DELETE FROM user WHERE username LIKE 'bulk%'",
		}
		for _, s := range steps {
			res := g.Exec(s)
			if res.Error != nil {
				return res.Error
			}
			fmt.Printf("%-60.60s 删了 %d 行\n", s, res.RowsAffected)
		}
		return nil
	}

	var n int64
	if err := g.Model(&model.PurchaseRequest{}).Where("pr_no LIKE 'PRBULK%'").Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		fmt.Printf("已经有 %d 张 PRBULK 单，跳过（要重造先 -delete）\n", n)
		return nil
	}

	uids, err := requesterIDs(g)
	if err != nil {
		return err
	}

	start := time.Now()
	now := time.Now()
	from := now.AddDate(-2, 0, 0)
	span := now.Sub(from)
	r := rand.New(rand.NewPCG(4, 5)) // 固定种子：每次造出来的分布一样，对比实验可重复

	for i := 0; i < total; i += batch {
		err := g.Transaction(func(tx *gorm.DB) error {
			return insertBatch(tx, r, uids, i, from, span)
		})
		if err != nil {
			return err
		}
		if (i+batch)%20000 == 0 {
			fmt.Printf("已写 %d 张\n", i+batch)
		}
	}
	fmt.Printf("造完 %d 张，用时 %v\n", total, time.Since(start).Round(time.Millisecond))
	return nil
}

// requesterIDs 返回 [张三, bulk001, …, bulk200] 的 id。造的申请人复制张三的密码哈希，能用同一个密码登录。
func requesterIDs(g *gorm.DB) ([]uint64, error) {
	var zs model.User
	if err := g.Where("username = ?", "zhangsan").First(&zs).Error; err != nil {
		return nil, fmt.Errorf("没找到张三，先跑 go run ./cmd/seed: %w", err)
	}
	for k := 1; k <= requesters; k++ {
		name := fmt.Sprintf("bulk%03d", k)
		err := g.Exec(`INSERT IGNORE INTO user (username, password_hash, real_name, role, approval_level, status)
			SELECT ?, password_hash, ?, 'requester', 0, 1 FROM user WHERE id = ?`, name, "批量申请人"+name[4:], zs.ID).Error
		if err != nil {
			return nil, err
		}
	}
	ids := []uint64{zs.ID}
	var rest []uint64
	if err := g.Model(&model.User{}).Where("username LIKE 'bulk%'").Order("username").Pluck("id", &rest).Error; err != nil {
		return nil, err
	}
	return append(ids, rest...), nil
}

// insertBatch 写第 i 张起的 batch 张单和它们的审批记录。id 越大时间越晚（和真实的自增 id 一样）。
func insertBatch(tx *gorm.DB, r *rand.Rand, uids []uint64, i int, from time.Time, span time.Duration) error {
	var prVals []string
	var prArgs []any
	type plan struct {
		no     string
		status model.PRStatus
		levels []int8
		cur    int8
		at     time.Time
	}
	plans := make([]plan, 0, batch)
	for j := i; j < i+batch; j++ {
		// 张三的 2000 张均匀插在 10 万张里（每 50 张一张），其余随机分给 200 个造的申请人
		uid := uids[1+r.IntN(len(uids)-1)]
		if j%(total/zhangsanN) == 0 {
			uid = uids[0]
		}
		at := from.Add(span * time.Duration(j) / total).Add(time.Duration(r.IntN(60)) * time.Second)
		amount := []int{800, 3000, 9000, 20000, 45000, 120000}[r.IntN(6)] + r.IntN(500)
		levels := []int8{1}
		if amount > 50000 {
			levels = []int8{1, 2, 3}
		} else if amount > 10000 {
			levels = []int8{1, 2}
		}
		st, cur := pickStatus(r, len(levels))
		p := plan{no: fmt.Sprintf("PRBULK%08d", j+1), status: st, levels: levels, cur: cur, at: at}
		plans = append(plans, p)
		var sub *time.Time
		if st != model.PRDraft {
			t := at.Add(time.Hour)
			sub = &t
		}
		prVals = append(prVals, "(?,?,?,?,?,?,?,?,?,?)")
		prArgs = append(prArgs, p.no, "批量造的申请", uid, amount, st, cur, 1, sub, at, at)
	}
	err := tx.Exec(`INSERT INTO purchase_request
		(pr_no, title, requester_id, total_amount, status, current_step, version, submitted_at, created_at, updated_at)
		VALUES `+strings.Join(prVals, ","), prArgs...).Error
	if err != nil {
		return err
	}

	// 拿回刚插入的 id（同一事务里按单号查）
	var rows []struct {
		ID   uint64
		PRNo string `gorm:"column:pr_no"`
	}
	if err := tx.Table("purchase_request").Select("id, pr_no").
		Where("pr_no BETWEEN ? AND ?", plans[0].no, plans[len(plans)-1].no).Scan(&rows).Error; err != nil {
		return err
	}
	idOf := make(map[string]uint64, len(rows))
	for _, x := range rows {
		idOf[x.PRNo] = x.ID
	}

	var arVals []string
	var arArgs []any
	for _, p := range plans {
		if p.status == model.PRDraft {
			continue // 草稿还没提交，没有审批记录
		}
		for k, lv := range p.levels {
			step := int8(k + 1)
			arVals = append(arVals, "(?,?,?,?,?)")
			arArgs = append(arArgs, idOf[p.no], step, lv, stepStatus(p.status, step, p.cur), p.at)
		}
	}
	if len(arVals) == 0 {
		return nil
	}
	return tx.Exec(`INSERT INTO approval_record (pr_id, step_no, required_level, status, created_at)
		VALUES `+strings.Join(arVals, ","), arArgs...).Error
}

// pickStatus 按比例选单据状态；审批中和已驳回的同时选出停在第几步。
func pickStatus(r *rand.Rand, steps int) (model.PRStatus, int8) {
	x := r.IntN(100)
	switch {
	case x < 3:
		return model.PRDraft, 0
	case x < 4:
		return model.PRApproving, int8(1 + r.IntN(steps))
	case x < 10:
		return model.PRRejected, int8(1 + r.IntN(steps))
	case x < 20:
		return model.PRApproved, 0
	default:
		return model.PROrdered, 0
	}
}

// stepStatus 第 step 步的审批记录状态：cur 之前都通过；审批中停在 cur 待审批；驳回在 cur，后面关闭。
func stepStatus(st model.PRStatus, step, cur int8) model.ApprovalStatus {
	switch st {
	case model.PRApproving:
		switch {
		case step < cur:
			return model.ApprovalPassed
		case step == cur:
			return model.ApprovalPending
		default:
			return model.ApprovalWaiting
		}
	case model.PRRejected:
		switch {
		case step < cur:
			return model.ApprovalPassed
		case step == cur:
			return model.ApprovalRejected
		default:
			return model.ApprovalClosed
		}
	default:
		return model.ApprovalPassed
	}
}
