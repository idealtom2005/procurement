package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"procurement/internal/llm"
)

// 历史会话（6-3 之后补）：右侧面板能列出以前的对话、点开接着聊。
// 给模型看的那份（store.go）太长会被压成摘要，原文就没了；翻历史要看原样，所以给人看的另存一份：
//
//	assistant:conv:{用户ID}:{对话ID}:log  List，一个元素是一轮里的一条（用户的问题 / 助手的回答）
//	assistant:convs:{用户ID}              ZSet，成员是对话 ID，分数是最后说话的时间（毫秒），按它排"最近的在上面"
//	assistant:titles:{用户ID}             Hash，对话 ID → 标题（这段对话的第一句话）
//
// 过期时间和对话一样：7 天没动就删。

// Turn 给人看的一条，字段和前端 AssistantPanel 的 Turn 一样，前端拿到直接画。
type Turn struct {
	Role    string `json:"role"` // user / assistant
	Content string `json:"content"`
	Steps   []Step `json:"steps,omitempty"` // 助手这一轮调了哪些工具
	Error   string `json:"error,omitempty"`
	Model   string `json:"model,omitempty"` // 这条是哪个模型答的
}

type Step struct {
	Tool   string `json:"tool"`
	Args   string `json:"args"`
	Result string `json:"result"`
}

// Conv 历史列表里的一行。
type Conv struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
}

const (
	maxLogTurns = 200 // 一段对话最多留多少条给人看的记录
	maxConvs    = 50  // 列表最多显示多少段对话
)

func (s *Store) indexKey(uid uint64) string { return fmt.Sprintf("assistant:convs:%d", uid) }
func (s *Store) titleKey(uid uint64) string { return fmt.Sprintf("assistant:titles:%d", uid) }

// Reply 把这一轮新产生的消息（agent.Run 的返回）整理成页面上那一条回答：文字拼起来，工具调用配上结果。
func Reply(out []llm.Message, errText string) Turn {
	t := Turn{Role: "assistant", Error: errText}
	at := map[string]int{} // tool_call_id → 它在 Steps 里的下标，用来把工具结果对回去
	for _, m := range out {
		switch m.Role {
		case "assistant":
			t.Content += m.Content
			t.Model = m.Model
			for _, tc := range m.ToolCalls {
				at[tc.ID] = len(t.Steps)
				t.Steps = append(t.Steps, Step{Tool: tc.Function.Name, Args: tc.Function.Arguments})
			}
		case "tool":
			if i, ok := at[m.ToolCallID]; ok {
				t.Steps[i].Result = cut(m.Content, 200) // 和推给页面的 tool_result 一样只留前 200 字
			}
		}
	}
	return t
}

// Record 记一轮：问题和回答追加到给人看的记录，这段对话挪到列表最上面；第一次记的时候用问题当标题。
func (s *Store) Record(ctx context.Context, uid uint64, cid string, question, reply Turn) error {
	k := s.key(uid, cid) + ":log"
	q, _ := json.Marshal(question)
	r, _ := json.Marshal(reply)
	ik, tk := s.indexKey(uid), s.titleKey(uid)
	_, err := s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.RPush(ctx, k, q, r)
		p.LTrim(ctx, k, -maxLogTurns, -1) // 只留最后 200 条
		p.Expire(ctx, k, s.ttl)
		p.ZAdd(ctx, ik, redis.Z{Score: float64(time.Now().UnixMilli()), Member: cid})
		p.HSetNX(ctx, tk, cid, cut(question.Content, 30)) // NX：已经有标题就不改
		p.Expire(ctx, ik, s.ttl)
		p.Expire(ctx, tk, s.ttl)
		return nil
	})
	return err
}

// List 这个用户最近的对话，新的在前。超过 7 天没动的对话 Redis 已经删了，这里顺手把它们从列表里去掉。
func (s *Store) List(ctx context.Context, uid uint64) ([]Conv, error) {
	ik, tk := s.indexKey(uid), s.titleKey(uid)
	expired := strconv.FormatInt(time.Now().Add(-s.ttl).UnixMilli(), 10)
	old, err := s.rdb.ZRangeByScore(ctx, ik, &redis.ZRangeBy{Min: "-inf", Max: "(" + expired}).Result()
	if err != nil {
		return nil, err
	}
	if len(old) > 0 {
		members := make([]any, len(old))
		for i, id := range old {
			members[i] = id
		}
		s.rdb.ZRem(ctx, ik, members...)
		s.rdb.HDel(ctx, tk, old...)
	}

	zs, err := s.rdb.ZRevRangeWithScores(ctx, ik, 0, maxConvs-1).Result()
	if err != nil {
		return nil, err
	}
	list := make([]Conv, 0, len(zs)) // 没有对话时给前端 []，不是 null
	if len(zs) == 0 {
		return list, nil
	}
	ids := make([]string, len(zs))
	for i, z := range zs {
		ids[i] = z.Member.(string)
	}
	titles, err := s.rdb.HMGet(ctx, tk, ids...).Result()
	if err != nil {
		return nil, err
	}
	for i, z := range zs {
		title, _ := titles[i].(string)
		list = append(list, Conv{ID: ids[i], Title: title, UpdatedAt: time.UnixMilli(int64(z.Score))})
	}
	return list, nil
}

// History 一段对话给人看的全部记录。对话不存在（过期了、或者是别人的）就是空的。
func (s *Store) History(ctx context.Context, uid uint64, cid string) ([]Turn, error) {
	raw, err := s.rdb.LRange(ctx, s.key(uid, cid)+":log", 0, -1).Result()
	if err != nil {
		return nil, err
	}
	turns := make([]Turn, 0, len(raw))
	for _, r := range raw {
		var t Turn
		if err := json.Unmarshal([]byte(r), &t); err != nil {
			return nil, err
		}
		turns = append(turns, t)
	}
	return turns, nil
}
