// Package mq 是 4-8 加的消息相关代码：本地消息表、投递程序（Relay）、消费者（Consumer）。
//
//	审批事务里 Save 插一行 outbox_event
//	→ Relay 捞出来发到 Kafka 的 topic
//	→ Consumer 收到，调处理函数（生成待下单），成功了才提交 offset
package mq

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// TopicPRApproved 申请批准了。key 是申请 id。
const TopicPRApproved = "pr.approved"

// PRApproved 是 pr.approved 消息的内容。
type PRApproved struct {
	PRID uint64 `json:"pr_id"`
}

// TopicMaterialChanged 物料新建、修改、停用了（4-9）。key 是物料 id：同一个物料的消息进同一个分区，按顺序处理。
// 消息里只放 id，不放改后的内容：消费者自己去 MySQL 查最新的，晚到、重复、乱序都不会把旧内容写进 ES。
const TopicMaterialChanged = "material.changed"

// MaterialChanged 是 material.changed 消息的内容。
type MaterialChanged struct {
	MaterialID uint64 `json:"material_id"`
}

// OutboxEvent 对应 outbox_event 表的一行。
type OutboxEvent struct {
	ID        uint64
	Topic     string
	MsgKey    string
	Payload   []byte // JSON
	Status    int8   // 0 待发送 1 已发送
	CreatedAt time.Time
	SentAt    *time.Time // 指针：没发送时是 NULL
}

func (OutboxEvent) TableName() string { return "outbox_event" }

// Save 往本地消息表插一条待发送的消息。tx 必须是业务自己的事务：
// 和业务数据一起提交、一起回滚，所以"业务成功了消息却没记下"不会发生。
// 这里不连 Kafka：Kafka 慢了、挂了，都不影响这个事务。
func Save(ctx context.Context, tx *gorm.DB, topic, key string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return tx.WithContext(ctx).Create(&OutboxEvent{Topic: topic, MsgKey: key, Payload: b}).Error
}
