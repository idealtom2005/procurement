package service

import (
	"slices"
	"testing"

	"github.com/shopspring/decimal"
)

// 表驱动：每一行是一个用例（输入、期望），下面一个循环跑完。加用例只加一行。
// 重点测边界：正好 1 万、多 1 分钱、正好 5 万、多 1 分钱。
func TestLevelsFor(t *testing.T) {
	cases := []struct {
		name  string
		total string
		want  []int8
	}{
		{"1 元", "1", []int8{1}},
		{"正好 1 万", "10000", []int8{1}},
		{"1 万多 1 分", "10000.01", []int8{1, 2}},
		{"3 万", "30000", []int8{1, 2}},
		{"正好 5 万", "50000", []int8{1, 2}},
		{"5 万多 1 分", "50000.01", []int8{1, 2, 3}},
		{"100 万", "1000000", []int8{1, 2, 3}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := levelsFor(decimal.RequireFromString(c.total))
			if !slices.Equal(got, c.want) {
				t.Errorf("levelsFor(%s) = %v，应该是 %v", c.total, got, c.want)
			}
		})
	}
}
