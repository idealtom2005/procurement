package app_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"procurement/internal/repository"
	"procurement/internal/service"
)

// 4-8：审批通过 → 本地消息表有一条（钩子默认 SaveApprovedEvent） → 消费者生成待下单（这里直接调处理函数，不经过 Kafka）
// → 重复消息不再生成 → 陈七在待下单上下单 → 再来消息也不动它。
func TestPendingPO(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	gen := service.NewPOService(e.gdb, repository.NewPRRepository(e.gdb), repository.NewPORepository(e.gdb),
		repository.NewMaterialRepository(e.gdb), repository.NewSupplierRepository(e.gdb), repository.NewQuoteRepository(e.gdb)).GeneratePending

	id := e.submittedPR(t) // 20 台显示器，审 1、2 两级
	for _, who := range []string{"lisi", "wangwu"} {
		if st, _, body := e.do(who, "POST", fmt.Sprintf("/purchase-requests/%d/approve", id), nil); st != 200 {
			t.Fatalf("%s 审批：%d %s", who, st, body)
		}
	}
	var outbox int64
	e.gdb.Raw("SELECT COUNT(*) FROM outbox_event WHERE topic = 'pr.approved' AND msg_key = ? AND status = 0", strconv.FormatUint(id, 10)).Scan(&outbox)
	if outbox != 1 {
		t.Fatalf("本地消息表应该有 1 条待发送，实际 %d", outbox)
	}
	// 测试的消息不用真的发出去：标成已发送，免得以后 server 的消费者再处理
	t.Cleanup(func() {
		e.gdb.Exec("UPDATE outbox_event SET status = 1 WHERE topic = 'pr.approved' AND msg_key = ?", strconv.FormatUint(id, 10))
	})

	type po struct {
		N      int64
		Status int8
		Total  string
	}
	poOf := func() po {
		var p po
		e.gdb.Raw("SELECT COUNT(*) n, MAX(status) status, MAX(total_amount) total FROM purchase_order WHERE pr_id = ?", id).Scan(&p)
		return p
	}

	for i := 1; i <= 2; i++ { // 同一条消息来两次
		if err := gen(ctx, nil, id); err != nil {
			t.Fatalf("第 %d 次处理消息：%v", i, err)
		}
	}
	if p := poOf(); p.N != 1 || p.Status != 0 {
		t.Fatalf("应该正好 1 张待下单（status 0），实际 %+v", p)
	}

	var sup uint64
	e.gdb.Raw("SELECT id FROM supplier WHERE code = 'S001'").Scan(&sup)
	body := map[string]any{"pr_id": id, // 6-1：每个物料选一家供应商，成交价 = 这家的报价（华信 1450）
		"items": []map[string]any{{"material_id": e.material, "supplier_id": sup}}}
	if st, _, b := e.do("chenqi", "POST", "/purchase-orders", body); st != 200 {
		t.Fatalf("陈七下单：%d %s", st, b)
	}
	if err := gen(ctx, nil, id); err != nil { // 下单之后消息又来一次
		t.Fatal(err)
	}
	if p := poOf(); p.N != 1 || p.Status != 1 || p.Total != "29000.00" {
		t.Fatalf("应该是 1 张待收货、总额 29000.00，实际 %+v", p)
	}
	if st, code, _ := e.do("chenqi", "POST", "/purchase-orders", body); st != 409 {
		t.Fatalf("再下一次应该 409，实际 %d/%d", st, code)
	}
}
