// bulkmaterial 是 4-9 的造数据工具：造 10 万条物料，用来复现"物料多了 LIKE 搜索又慢又搜不准"。
//
//	go run ./cmd/bulkmaterial          // 造数据（已经造过就跳过）
//	go run ./cmd/bulkmaterial -delete  // 只删掉它造的数据
//
// 只新增，不动已有物料：造的编码都以 MBULK 开头。名称是"品牌 + 品类 + 序号"（不重名），规格是型号和参数，
// 比如"戴尔 27 寸显示器 1 / 4K IPS B331"、"得力 中性笔 2 / 0.5mm 黑色 K512"。
// cmd/demo 只清单据表，不清物料，所以跑 demo 不会删掉这 10 万条物料。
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

	"procurement/internal/config"
	"procurement/internal/db"
	"procurement/internal/logger"
)

const (
	total = 100000
	batch = 1000
)

// kind 是一类物料：几个品牌、一个品类名、单位、分类、规格从 specs 里挑一个，价格在 [lo, hi) 里随机。
type kind struct {
	brands   []string
	names    []string // 品类名，可能带尺寸，如 "27 寸显示器"
	specs    []string
	unit     string
	category string
	lo, hi   int
}

var kinds = []kind{
	{[]string{"戴尔", "联想", "AOC", "飞利浦", "三星", "华为"}, []string{"24 寸显示器", "27 寸显示器", "32 寸显示器", "34 寸带鱼屏显示器"},
		[]string{"2K IPS", "4K IPS", "1080P VA", "2K 165Hz", "4K Type-C"}, "台", "电脑外设", 600, 4000},
	{[]string{"罗技", "雷蛇", "达尔优", "联想", "小米"}, []string{"机械键盘", "无线键盘", "键鼠套装"},
		[]string{"87 键 青轴", "104 键 红轴", "蓝牙 静音", "有线 USB"}, "个", "电脑外设", 80, 800},
	{[]string{"罗技", "雷蛇", "小米", "华为"}, []string{"无线鼠标", "有线鼠标", "人体工学鼠标"},
		[]string{"蓝牙 静音", "USB 1600DPI", "双模 充电"}, "个", "电脑外设", 40, 500},
	{[]string{"联想", "戴尔", "惠普", "华为", "苹果"}, []string{"笔记本电脑", "台式电脑", "一体机"},
		[]string{"i5 16G 512G", "i7 32G 1T", "R7 16G 1T", "M3 16G 512G"}, "台", "电脑整机", 3500, 15000},
	{[]string{"得力", "晨光", "齐心", "百乐"}, []string{"中性笔", "签字笔", "圆珠笔", "记号笔"},
		[]string{"0.5mm 黑色", "0.7mm 蓝色", "0.38mm 红色"}, "盒", "办公用品", 10, 60},
	{[]string{"得力", "晨光", "齐心"}, []string{"笔记本", "便利贴", "文件夹", "档案盒", "订书机"},
		[]string{"A5 80 页", "B5 线圈", "76x76mm", "A4 蓝色", "24/6 钉"}, "个", "办公用品", 3, 50},
	{[]string{"得力", "晨光", "亚太森博"}, []string{"A4 打印纸", "A3 打印纸"},
		[]string{"70g 500 张/包", "80g 500 张/包"}, "箱", "办公用品", 100, 300},
	{[]string{"惠普", "佳能", "兄弟", "得力"}, []string{"硒鼓", "墨盒", "碳粉"},
		[]string{"黑色 标准容量", "彩色 大容量", "适用 M1136"}, "个", "打印耗材", 50, 700},
	{[]string{"华为", "TP-LINK", "H3C", "小米"}, []string{"路由器", "交换机", "无线 AP"},
		[]string{"千兆 8 口", "WiFi6 AX3000", "24 口 PoE"}, "台", "网络设备", 100, 3000},
	{[]string{"西昊", "永艺", "得力"}, []string{"办公椅", "办公桌", "文件柜"},
		[]string{"网布 带头枕", "1.4 米 钢架", "四门 铁皮"}, "张", "办公家具", 200, 2000},
}

func main() {
	del := flag.Bool("delete", false, "只删除 bulkmaterial 造的物料")
	flag.Parse()
	if err := run(*del); err != nil {
		slog.Error("bulkmaterial 失败", "err", err)
		os.Exit(1)
	}
}

func run(del bool) error {
	cfg, err := config.Load("config.yaml")
	if err != nil {
		return err
	}
	cfg.MySQL.SQLLog = false
	log, err := logger.New(cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		return err
	}
	gdb, err := db.Open(cfg.MySQL, log)
	if err != nil {
		return err
	}
	g := gdb.WithContext(context.Background())

	if del {
		res := g.Exec("DELETE FROM material WHERE code LIKE 'MBULK%'")
		fmt.Printf("删了 %d 条物料\n", res.RowsAffected)
		return res.Error
	}

	var n int64
	if err := g.Table("material").Where("code LIKE 'MBULK%'").Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		fmt.Printf("已经有 %d 条 MBULK 物料，跳过（要重造先 -delete）\n", n)
		return nil
	}

	start := time.Now()
	r := rand.New(rand.NewPCG(4, 9)) // 固定种子，每次造出来一样
	used := map[string]int{}         // 每个"品牌 + 品类"已经用了几次，拿来编号
	for i := 0; i < total; i += batch {
		vals := make([]string, 0, batch)
		args := make([]any, 0, batch*7)
		for j := i; j < i+batch; j++ {
			k := kinds[r.IntN(len(kinds))]
			name := k.brands[r.IntN(len(k.brands))] + " " + k.names[r.IntN(len(k.names))]
			used[name]++
			name = fmt.Sprintf("%s %d", name, used[name])
			// 型号带个编号，让每条物料的规格不完全一样
			spec := fmt.Sprintf("%s %c%d", k.specs[r.IntN(len(k.specs))], 'A'+rune(r.IntN(26)), 100+r.IntN(900))
			price := k.lo + r.IntN(k.hi-k.lo)
			vals = append(vals, "(?,?,?,?,?,?,1)")
			args = append(args, fmt.Sprintf("MBULK%06d", j+1), name, spec, k.unit, k.category, price)
		}
		err := g.Exec("INSERT INTO material (code, name, spec, unit, category, ref_price, status) VALUES "+
			strings.Join(vals, ","), args...).Error
		if err != nil {
			return err
		}
	}
	fmt.Printf("造完 %d 条物料，用时 %v\n", total, time.Since(start).Round(time.Millisecond))
	return nil
}
