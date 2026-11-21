package mqtt

import (
	"context"
	"strings"
	"sync"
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

// retainGuard serializes what mochi-mqtt v2.7.9 does not: the retained
// index writes a topic node's retainPath (a plain string) when a retained
// message is published or cleared, and reads it without a lock while a
// SUBSCRIBE collects the retained messages matching its filter. A wildcard
// subscription racing a retained publish is a data race on the string
// header (a torn read can crash the process). The guard takes a read lock
// while a client's SUBSCRIBE is processed and a write lock while its
// retained PUBLISH (or retained Last Will) is, so the two never overlap.
//
// The lock is taken in OnPacketRead (before the library's validation) and
// released in OnPacketProcessed; packets that fail validation never reach
// that hook, so OnDisconnect (the connection ends then) and the client's
// next packet release it as well. Packets of one client are processed one
// at a time, so one entry per client suffices.
type retainGuard struct {
	mochi.HookBase
	mu   sync.RWMutex
	held sync.Map // *mochi.Client -> bool (true: write lock)
}

func (g *retainGuard) ID() string { return "smarthome-retain-guard" }

func (g *retainGuard) Provides(b byte) bool {
	switch b {
	case mochi.OnPacketRead, mochi.OnPacketProcessed, mochi.OnDisconnect, mochi.OnWill, mochi.OnWillSent:
		return true
	}
	return false
}

func (g *retainGuard) acquire(cl *mochi.Client, write bool) {
	g.release(cl)
	if write {
		g.mu.Lock()
	} else {
		g.mu.RLock()
	}
	g.held.Store(cl, write)
}

func (g *retainGuard) release(cl *mochi.Client) {
	v, ok := g.held.LoadAndDelete(cl)
	if !ok {
		return
	}
	if v.(bool) {
		g.mu.Unlock()
	} else {
		g.mu.RUnlock()
	}
}

func (g *retainGuard) OnPacketRead(cl *mochi.Client, pk packets.Packet) (packets.Packet, error) {
	switch {
	case pk.FixedHeader.Type == packets.Subscribe:
		g.acquire(cl, false)
	case pk.FixedHeader.Type == packets.Publish && pk.FixedHeader.Retain:
		g.acquire(cl, true)
	default:
		g.release(cl)
	}
	return pk, nil
}

func (g *retainGuard) OnPacketProcessed(cl *mochi.Client, _ packets.Packet, _ error) { g.release(cl) }

func (g *retainGuard) OnDisconnect(cl *mochi.Client, _ error, _ bool) { g.release(cl) }

// OnWill/OnWillSent bracket the publication (and retention) of a Last Will.
func (g *retainGuard) OnWill(cl *mochi.Client, will mochi.Will) (mochi.Will, error) {
	g.acquire(cl, true)
	return will, nil
}

func (g *retainGuard) OnWillSent(cl *mochi.Client, _ packets.Packet) { g.release(cl) }
