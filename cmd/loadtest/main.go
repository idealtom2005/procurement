// loadtest 用 N 个 goroutine 持续请求一个 GET 接口，打印 QPS、平均耗时、P99。
// 用法：go run ./cmd/loadtest -path /api/v1/suppliers/1 -user chenqi -c 50 -d 10s
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"
)

func main() {
	path := flag.String("path", "/api/v1/purchase-requests/1", "")
	user := flag.String("user", "zhangsan", "")
	c := flag.Int("c", 50, "并发数")
	d := flag.Duration("d", 10*time.Second, "")
	// 8080 是线上演示在用的那个应用；压 K8s 那套要写 -base http://localhost:8088/app
	base := flag.String("base", "http://localhost:8080", "地址，后面直接接 -path")
	pass := flag.String("pass", "dev123456", "登录密码")
	flag.Parse()
	b, _ := json.Marshal(map[string]string{"username": *user, "password": *pass})
	resp, err := http.Post(*base+"/api/v1/auth/login", "application/json", bytes.NewReader(b))
	if err != nil {
		panic(err)
	}
	var lr struct{ Data struct{ Token string } }
	json.NewDecoder(resp.Body).Decode(&lr)
	resp.Body.Close()
	if lr.Data.Token == "" { // 不检查的话，后面全是 401，还以为压的是正常请求
		fmt.Println("登录失败，状态码", resp.StatusCode)
		os.Exit(1)
	}
	tr := &http.Transport{MaxIdleConnsPerHost: *c}
	cl := &http.Client{Transport: tr}
	var mu sync.Mutex
	var lat []time.Duration
	codes := map[int]int{}
	end := time.Now().Add(*d)
	var wg sync.WaitGroup
	for i := 0; i < *c; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(end) {
				req, _ := http.NewRequest("GET", *base+*path, nil)
				req.Header.Set("Authorization", "Bearer "+lr.Data.Token)
				t := time.Now()
				r, err := cl.Do(req)
				code := -1
				if err == nil {
					io.Copy(io.Discard, r.Body)
					r.Body.Close()
					code = r.StatusCode
				}
				el := time.Since(t)
				mu.Lock()
				lat = append(lat, el)
				codes[code]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	var sum time.Duration
	for _, l := range lat {
		sum += l
	}
	n := len(lat)
	failed := n - codes[http.StatusOK] // -1 是没收到回答（连不上、中途断开）
	fmt.Printf("%s 并发 %d：%d 个请求，QPS %.0f，平均 %v，P99 %v，失败 %d，状态码 %v\n", *path, *c, n,
		float64(n)/d.Seconds(), (sum / time.Duration(n)).Round(time.Microsecond*100), lat[n*99/100].Round(time.Microsecond*100), failed, codes)
}
