package db

import (
	"sync"
	"testing"

	"gorm.io/gorm/schema"

	"procurement/internal/model"
)

// 检查结构体到表名的映射。有人删掉 SingularTable，这个测试会失败，而不是等到线上报 "Table ... doesn't exist"。
func TestTableNames(t *testing.T) {
	cases := []struct {
		model any
		want  string
	}{
		{&model.User{}, "user"},
	}
	for _, c := range cases {
		s, err := schema.Parse(c.model, &sync.Map{}, Naming)
		if err != nil {
			t.Fatal(err)
		}
		// GORM 默认规则下的表名，打印出来对比
		d, _ := schema.Parse(c.model, &sync.Map{}, schema.NamingStrategy{})
		t.Logf("%T → 我们的规则: %s，GORM 默认: %s", c.model, s.Table, d.Table)
		if s.Table != c.want {
			t.Errorf("%T 的表名是 %s，应该是 %s", c.model, s.Table, c.want)
		}
	}
}
