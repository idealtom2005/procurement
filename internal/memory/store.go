// Package memory 是采购助手的记忆（6-3）：对话存在服务端 Redis 里，太长了把旧的压成摘要。
package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"procurement/internal/llm"
)

// Store 把一段对话存在 Redis（第 1 章）。一段对话两个 key：
//
//	assistant:conv:{用户ID}:{对话ID}          List，一个元素是一条消息的 JSON，user / assistant（含 tool_calls）/ tool 都存
//	assistant:conv:{用户ID}:{对话ID}:summary  String，更早的内容压成的摘要（第 2 章）
//
// key 里带用户 ID：别人拿到对话 ID 也读不到，因为用户 ID 取自登录 token，不是前端传的。
type Store struct {
	rdb *redis.Client
	ttl time.Duration // 多久没人聊就整段删掉
}

func NewStore(rdb *redis.Client, ttl time.Duration) *Store { return &Store{rdb: rdb, ttl: ttl} }

func (s *Store) key(uid uint64, cid string) string {
	return fmt.Sprintf("assistant:conv:%d:%s", uid, cid)
}

// Load 读出摘要和全部消息。对话不存在时两个都是空的，不算错。
func (s *Store) Load(ctx context.Context, uid uint64, cid string) (string, []llm.Message, error) {
	k := s.key(uid, cid)
	summary, err := s.rdb.Get(ctx, k+":summary").Result()
	if err != nil && !errors.Is(err, redis.Nil) { // redis.Nil = key 不存在
		return "", nil, err
	}
	raw, err := s.rdb.LRange(ctx, k, 0, -1).Result()
	if err != nil {
		return "", nil, err
	}
	msgs := make([]llm.Message, 0, len(raw))
	for _, r := range raw {
		var m llm.Message
		if err := json.Unmarshal([]byte(r), &m); err != nil {
			return "", nil, err
		}
		msgs = append(msgs, m)
	}
	return summary, msgs, nil
}

// Append 把这一轮新产生的消息追加到末尾，并把过期时间往后推。
func (s *Store) Append(ctx context.Context, uid uint64, cid string, msgs ...llm.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	k := s.key(uid, cid)
	vals := make([]any, len(msgs))
	for i, m := range msgs {
		b, _ := json.Marshal(m)
		vals[i] = b
	}
	// TxPipeline = MULTI … EXEC：几条命令一次发过去、一起执行，不会只写了一半
	_, err := s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.RPush(ctx, k, vals...)
		p.Expire(ctx, k, s.ttl)
		p.Expire(ctx, k+":summary", s.ttl)
		return nil
	})
	return err
}

// Replace 压缩后整段换掉：新摘要 + 留下的最近几轮（第 2 章）。
func (s *Store) Replace(ctx context.Context, uid uint64, cid, summary string, keep []llm.Message) error {
	k := s.key(uid, cid)
	_, err := s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, k+":summary", summary, s.ttl)
		p.Del(ctx, k)
		for _, m := range keep {
			b, _ := json.Marshal(m)
			p.RPush(ctx, k, b)
		}
		p.Expire(ctx, k, s.ttl)
		return nil
	})
	return err
}
