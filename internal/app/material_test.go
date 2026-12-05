package app_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"procurement/internal/config"
	"procurement/internal/repository"
	"procurement/internal/search"
	"procurement/internal/service"
)

// 4-9：物料改名 → 本地消息表有一条 material.changed → 同步函数（消费者调的那个）写进 ES → 同义词、少空格都能搜到新名字。
// 用单独的测试索引 material_test，不动正式的 material 索引。没起 ES 就跳过。
func TestMaterialSearchSync(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	cfg, _ := config.Load("../../config.yaml")
	es := search.New(cfg.ES.Addr, "material_test")
	if err := es.DropIndex(ctx); err != nil {
		t.Skipf("连不上 ES，跳过（先 docker compose up -d）：%v", err)
	}
	if err := es.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = es.DropIndex(ctx) })

	repo := repository.NewMaterialRepository(e.gdb)
	svc := service.NewMaterialService(e.gdb, repo, es)
	id := e.material // M001 27 寸显示器
	orig, err := repo.Get(ctx, nil, id)
	if err != nil {
		t.Fatal(err)
	}
	key := strconv.FormatUint(id, 10)
	t.Cleanup(func() {
		// 改回原名；测试产生的消息标成已发送，免得 server 的消费者再处理
		e.gdb.Exec("UPDATE material SET name = ? WHERE id = ?", orig.Name, id)
		e.gdb.Exec("UPDATE outbox_event SET status = 1 WHERE topic = 'material.changed' AND msg_key = ?", key)
	})

	searchHas := func(q, name string) bool {
		t.Helper()
		if err := es.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		list, _, err := es.Search(ctx, q, 1, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range list {
			if m.ID == id && m.Name == name {
				return true
			}
		}
		return false
	}

	if err := svc.SyncToES(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"显示屏", "27寸显示器", "显示器 27寸"} {
		if !searchHas(q, orig.Name) {
			t.Errorf("搜「%s」应该搜到「%s」", q, orig.Name)
		}
	}

	// 张三没有 material:write，不能改物料
	if st, _, body := e.do("zhangsan", "PUT", fmt.Sprintf("/materials/%d", id), map[string]any{"name": "x", "unit": "台"}); st != 403 {
		t.Fatalf("张三改物料应该 403，实际 %d %s", st, body)
	}

	newName := "27 寸护眼显示器"
	in := service.MaterialInput{Name: newName, Spec: orig.Spec, Unit: orig.Unit, Category: orig.Category, RefPrice: orig.RefPrice}
	if err := svc.Update(ctx, id, in); err != nil {
		t.Fatal(err)
	}
	var n int64
	e.gdb.Raw("SELECT COUNT(*) FROM outbox_event WHERE topic = 'material.changed' AND msg_key = ? AND status = 0", key).Scan(&n)
	if n < 1 {
		t.Fatalf("本地消息表应该有待发送的 material.changed")
	}
	if searchHas("护眼显示器", newName) {
		t.Fatal("还没同步，ES 里不应该有新名字")
	}
	for i := 0; i < 2; i++ { // 同一条消息处理两次，结果一样
		if err := svc.SyncToES(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if !searchHas("护眼显示屏", newName) {
		t.Fatalf("同步后搜「护眼显示屏」应该搜到「%s」", newName)
	}
}
