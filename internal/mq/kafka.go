package mq

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/segmentio/kafka-go"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EnsureTopic 没有这个 topic 就建一个（partitions 个分区，单节点所以 1 个副本）。已经有了不报错。
func EnsureTopic(broker, topic string, partitions int) error {
	conn, err := kafka.Dial("tcp", broker)
	if err != nil {
		return err
	}
	defer conn.Close()
	// 建 topic 要找集群的 controller 节点；单节点时就是它自己
	ctrl, err := conn.Controller()
	if err != nil {
		return err
	}
	cc, err := kafka.Dial("tcp", net.JoinHostPort(ctrl.Host, strconv.Itoa(ctrl.Port)))
	if err != nil {
		return err
	}
	defer cc.Close()
	err = cc.CreateTopics(kafka.TopicConfig{Topic: topic, NumPartitions: partitions, ReplicationFactor: 1})
	if errors.Is(err, kafka.TopicAlreadyExists) {
		return nil
	}
	return err
}

// ---------- 投递程序（生产者） ----------

// NewWriter 生产者。
//   - Balancer Hash：按 key 算分区，同一张申请的消息总进同一个分区。
//   - RequiredAcks RequireAll：分区的所有副本都写好才算成功（单节点就是写好这一份）。
//   - BatchTimeout：默认攒 1 秒再发一批，这里 10ms，审批完很快就能发出去。
//   - MaxAttempts 2：Kafka 挂了别在这里久等，下一轮 Relay 会再试。
func NewWriter(brokers []string) *kafka.Writer {
	return &kafka.Writer{
		Addr:         kafka.TCP(brokers...),
		Balancer:     &kafka.Hash{},
		RequiredAcks: kafka.RequireAll,
		BatchTimeout: 10 * time.Millisecond,
		MaxAttempts:  2,
		WriteTimeout: 3 * time.Second,
	}
}

// Relay 投递程序：每隔一会儿把 outbox_event 里待发送的消息发到 Kafka，发成功改成已发送。
type Relay struct {
	db       *gorm.DB
	w        *kafka.Writer
	Interval time.Duration // 多久扫一次表
}

func NewRelay(db *gorm.DB, w *kafka.Writer) *Relay {
	return &Relay{db: db, w: w, Interval: 200 * time.Millisecond}
}

// Run 一直跑到 ctx 取消。发失败只打日志，消息还在表里，下一轮再发。
// 正在发的这一批不跟着 ctx 取消：Kafka 收到了、却没来得及标成已发送，别的副本会再发一遍。
func (r *Relay) Run(ctx context.Context) {
	t := time.NewTicker(r.Interval)
	defer t.Stop()
	for {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		_, err := r.SendOnce(sctx)
		cancel()
		if err != nil {
			slog.WarnContext(ctx, "投递失败，消息留在本地消息表，下一轮再发", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SendOnce 发一批（最多 100 条），返回发了几条。
// 顺序是"先发 Kafka，再改已发送"：发完、改之前挂了，下次会再发一次（至少一次），消费者要能接受重复。
// 反过来"先改再发"，改完、发之前挂了，这条就永远不发了（丢消息），所以不这样写。
//
// 几个副本会同时扫这张表，所以查的时候就把行锁住，直到标成已发送才放开：
//   - FOR UPDATE SKIP LOCKED：别人锁住的行直接跳过，去拿后面的，不排队等。各发各的，不会重复。
//   - 读已提交：默认的可重复读会连行后面的空隙一起锁（间隙锁），发 Kafka 期间审批就插不进新消息，要等。
//     实测可重复读下插入会锁等待超时，读已提交下马上成功。
//
// 不同批次之间不再保证先后。现在的两种消息都不怕：批准一张申请只有一条；物料变更是收到后再查最新的。
func (r *Relay) SendOnce(ctx context.Context) (n int, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		n, err = r.sendBatch(ctx, tx)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	return n, err
}

func (r *Relay) sendBatch(ctx context.Context, tx *gorm.DB) (int, error) {
	var evs []OutboxEvent
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
		Where("status = 0").Order("id").Limit(100).Find(&evs).Error; err != nil {
		return 0, err
	}
	if len(evs) == 0 {
		return 0, nil
	}
	msgs := make([]kafka.Message, len(evs))
	ids := make([]uint64, len(evs))
	for i, e := range evs {
		msgs[i] = kafka.Message{Topic: e.Topic, Key: []byte(e.MsgKey), Value: e.Payload}
		ids[i] = e.ID
	}
	if err := r.w.WriteMessages(ctx, msgs...); err != nil {
		return 0, err
	}
	err := tx.Model(&OutboxEvent{}).Where("id IN ?", ids).
		Updates(map[string]any{"status": 1, "sent_at": time.Now()}).Error
	return len(evs), err
}

// ---------- 消费者 ----------

// Handler 处理一条消息。返回 error 表示没处理成功：offset 不提交，过一会儿重试这条。
type Handler func(ctx context.Context, m kafka.Message) error

// Consumer 消费者组里的一个消费者。
type Consumer struct {
	cfg   kafka.ReaderConfig
	r     *kafka.Reader
	h     Handler
	Retry time.Duration // 处理失败、连不上 Kafka 后等多久再试
}

// NewConsumer 加入消费者组 group，读 topic。
//   - GroupID：同组的消费者分着读各个分区；组在 Kafka 里记着每个分区读到哪（offset）。
//   - StartOffset FirstOffset：这个组第一次读（还没提交过 offset）时从最早的消息开始，不漏掉。
//   - CommitInterval 0：每次 CommitMessages 都马上同步提交。
func NewConsumer(brokers []string, group, topic string, h Handler) *Consumer {
	cfg := kafka.ReaderConfig{
		Brokers:        brokers,
		GroupID:        group,
		Topic:          topic,
		StartOffset:    kafka.FirstOffset,
		MaxWait:        500 * time.Millisecond,
		CommitInterval: 0,
	}
	return &Consumer{cfg: cfg, r: kafka.NewReader(cfg), h: h, Retry: time.Second}
}

// Run 一直读到 ctx 取消。一条消息：取出来 → 处理 → 处理成功才提交 offset。
//   - 处理失败：原地重试这一条，不跳过（跳过就等于丢了）。
//   - 连不上 Kafka（停了、重启中）：kafka-go 会把错误返回给 FetchMessage，不能就此退出，
//     关掉旧的 Reader、等一会儿、建一个新的重新加入消费者组。没提交的消息之后会再读到。
func (c *Consumer) Run(ctx context.Context) error {
	for {
		// FetchMessage 只取不提交；ReadMessage 是取了就自动提交，处理失败也算读过了，所以不用它
		m, err := c.r.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			slog.WarnContext(ctx, "从 Kafka 取消息失败，重连", "err", err)
			if !c.reconnect(ctx) {
				return nil
			}
			continue
		}
		for {
			err := c.h(ctx, m)
			if err == nil {
				break
			}
			slog.WarnContext(ctx, "处理消息失败，稍后重试", "topic", m.Topic, "partition", m.Partition, "offset", m.Offset, "err", err)
			if !sleep(ctx, c.Retry) {
				return nil
			}
		}
		if err := c.r.CommitMessages(ctx, m); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			// 提交失败：这条会再读到一次，处理是幂等的，没关系
			slog.WarnContext(ctx, "提交 offset 失败，重连", "err", err)
			if !c.reconnect(ctx) {
				return nil
			}
		}
	}
}

// reconnect 关掉旧 Reader，等 Retry，建新的。ctx 取消了返回 false。
func (c *Consumer) reconnect(ctx context.Context) bool {
	c.r.Close()
	if !sleep(ctx, c.Retry) {
		c.r = kafka.NewReader(c.cfg) // 保证 Close 有东西可关
		return false
	}
	c.r = kafka.NewReader(c.cfg)
	return true
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (c *Consumer) Close() error { return c.r.Close() }

// PRApprovedHandler 把 pr.approved 消息交给"生成待下单"。gen 传 nil 事务：消费者自己用一条连接。
// 消息格式不对的直接跳过（重试也不会好），只打日志。
func PRApprovedHandler(gen func(ctx context.Context, tx *gorm.DB, prID uint64) error) Handler {
	return func(ctx context.Context, m kafka.Message) error {
		var ev PRApproved
		if err := json.Unmarshal(m.Value, &ev); err != nil || ev.PRID == 0 {
			slog.ErrorContext(ctx, "pr.approved 消息格式不对，跳过", "value", string(m.Value))
			return nil
		}
		return gen(ctx, nil, ev.PRID)
	}
}

// MaterialChangedHandler 把 material.changed 交给 sync（按 id 把物料从 MySQL 同步到 ES）。
func MaterialChangedHandler(sync func(ctx context.Context, id uint64) error) Handler {
	return func(ctx context.Context, m kafka.Message) error {
		var ev MaterialChanged
		if err := json.Unmarshal(m.Value, &ev); err != nil || ev.MaterialID == 0 {
			slog.ErrorContext(ctx, "material.changed 消息格式不对，跳过", "value", string(m.Value))
			return nil
		}
		return sync(ctx, ev.MaterialID)
	}
}
