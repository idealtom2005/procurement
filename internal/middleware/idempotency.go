package middleware

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"procurement/internal/apperr"
)

// HeaderIdemKey 是幂等键的请求头。前端打开"确认收货"页面时生成一个随机串，这个页面上点几次、网络重试几次都带同一个。
const HeaderIdemKey = "Idempotency-Key"

const inProgress = "processing"

// saved 是第一次请求处理完以后存进 Redis 的结果，之后同一个键再来就原样返回它。
type saved struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"` // json.RawMessage：已经是 JSON 的字节，存取时原样放着，不再解析
}

// Idempotent 让带 Idempotency-Key 的请求"提交几次都只做一次"：
//  1. SET key "processing" NX EX ttl：只有第一个请求能写进去（NX = 不存在才写），它去执行 handler
//  2. 写不进去说明之前来过：还在处理就返回 409 40902；已经处理完就把存下的结果原样返回
//  3. 第一个请求成功（2xx）就把状态码和响应体存进这个 key；失败就删掉 key，让用户改了参数还能重新提交
//
// 键里带上用户 id 和路径：不同人、不同接口用了同一个随机串也不会串。
// 没带请求头的请求直接放行（老客户端照常能用，只是没有幂等保护）。
// Redis 出错也放行：和 4-6 一样，Redis 坏了不能让收货不可用；数量超不超仍由条件更新挡住。
func Idempotent(rdb *redis.Client, ttl time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		idem := c.GetHeader(HeaderIdemKey)
		if idem == "" {
			c.Next()
			return
		}
		ctx := c.Request.Context()
		if !validID.MatchString(idem) { // 和 X-Request-ID 一样只收字母数字横线下划线、最长 64，防止塞超长串占 Redis
			abort(c, apperr.BadRequest("Idempotency-Key 格式不对"))
			return
		}
		key := fmt.Sprintf("idem:%d:%s:%s", c.GetUint64("userID"), c.FullPath(), idem)

		// SetNX：key 不存在才写，返回 true；已经有了就不写，返回 false。判断和写是 Redis 一条命令完成的，两个请求不可能都拿到 true
		first, err := rdb.SetNX(ctx, key, inProgress, ttl).Result()
		if err != nil {
			slog.WarnContext(ctx, "幂等键写入失败，不做幂等直接处理", "key", key, "err", err)
			c.Next()
			return
		}
		if !first {
			replay(c, rdb, key)
			return
		}

		// 换掉 c.Writer：handler 写响应时同时抄一份到 buf，处理完才知道要存什么
		w := &teeWriter{ResponseWriter: c.Writer}
		c.Writer = w
		c.Next()

		if w.Status() >= 200 && w.Status() < 300 {
			b, _ := json.Marshal(saved{Status: w.Status(), Body: w.buf.Bytes()})
			if err := rdb.Set(ctx, key, b, ttl).Err(); err != nil {
				slog.WarnContext(ctx, "幂等结果保存失败", "key", key, "err", err)
			}
			return
		}
		// 失败了（数量超了、参数错）：删掉键，用户改完可以用同一个键再提交
		if err := rdb.Del(ctx, key).Err(); err != nil {
			slog.WarnContext(ctx, "幂等键删除失败，要等过期", "key", key, "err", err)
		}
	}
}

// replay 处理"这个键之前来过"：还在处理就 409，处理完了就原样返回第一次的结果。
func replay(c *gin.Context, rdb *redis.Client, key string) {
	ctx := c.Request.Context()
	v, err := rdb.Get(ctx, key).Result()
	switch {
	case err == redis.Nil: // 刚好过期或第一个请求失败删掉了：让用户重新提交
		abort(c, apperr.ErrInProgress)
	case err != nil:
		slog.WarnContext(ctx, "读幂等结果失败", "key", key, "err", err)
		abort(c, apperr.ErrInProgress)
	case v == inProgress:
		abort(c, apperr.ErrInProgress)
	default:
		var s saved
		if json.Unmarshal([]byte(v), &s) != nil {
			abort(c, apperr.ErrInProgress)
			return
		}
		c.Header("Idempotent-Replayed", "true") // 告诉前端这是重放的结果，不是又做了一次
		c.Data(s.Status, "application/json; charset=utf-8", s.Body)
		c.Abort()
	}
}

// teeWriter 包住 gin 原来的 ResponseWriter（嵌入，其他方法都沿用），只改写 Write：照常写给客户端，同时抄一份。
type teeWriter struct {
	gin.ResponseWriter
	buf bytes.Buffer
}

func (w *teeWriter) Write(b []byte) (int, error) {
	w.buf.Write(b)
	return w.ResponseWriter.Write(b)
}
