package mqtt

import (
	"context"
	"strings"
	"time"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/storage"
	"github.com/mochi-mqtt/server/v2/packets"

	"smarthome/internal/store"
)

// retainedHook persists retained messages in SQLite and restores them when
// the broker starts. $-topics (the broker's own $SYS values) are not kept.
type retainedHook struct {
	mochi.HookBase
	b *Broker
}

func (h *retainedHook) ID() string { return "smarthome-retained" }

func (h *retainedHook) Provides(b byte) bool {
	return b == mochi.OnRetainMessage || b == mochi.OnRetainedExpired || b == mochi.StoredRetainedMessages
}

func (h *retainedHook) OnRetainedExpired(topic string) {
	if _, err := h.b.db.Exec(`DELETE FROM mqtt_retained WHERE topic = ?`, topic); err != nil {
		h.b.log.Error("mqtt: delete expired retained message", "topic", topic, "err", err)
	}
}

func (h *retainedHook) OnRetainMessage(_ *mochi.Client, pk packets.Packet, _ int64) {
	if strings.HasPrefix(pk.TopicName, "$") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var err error
	if len(pk.Payload) == 0 { // an empty retained payload clears the topic
		_, err = h.b.db.ExecContext(ctx, `DELETE FROM mqtt_retained WHERE topic = ?`, pk.TopicName)
	} else {
		_, err = h.b.db.ExecContext(ctx,
			`INSERT INTO mqtt_retained(topic, payload, qos, updated_at) VALUES (?, ?, ?, ?)
			 ON CONFLICT(topic) DO UPDATE SET payload = excluded.payload, qos = excluded.qos, updated_at = excluded.updated_at`,
			pk.TopicName, pk.Payload, int(pk.FixedHeader.Qos), store.FormatTime(time.Now()))
	}
	if err != nil {
		h.b.log.Error("mqtt: persist retained message", "topic", pk.TopicName, "err", err)
	}
}

func (h *retainedHook) StoredRetainedMessages() ([]storage.Message, error) {
	rows, err := h.b.db.Query(`SELECT topic, payload, qos, updated_at FROM mqtt_retained ORDER BY topic`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storage.Message
	for rows.Next() {
		var topic, updated string
		var payload []byte
		var qos int
		if err := rows.Scan(&topic, &payload, &qos, &updated); err != nil {
			return nil, err
		}
		created := time.Now()
		if t, err := store.ParseTime(updated); err == nil {
			created = t
		}
		out = append(out, storage.Message{
			ID:        storage.RetainedKey + "_" + topic,
			T:         storage.RetainedKey,
			TopicName: topic,
			Payload:   payload,
			Created:   created.Unix(),
			FixedHeader: packets.FixedHeader{
				Type:   packets.Publish,
				Retain: true,
				Qos:    byte(qos),
			},
		})
	}
	return out, rows.Err()
}
