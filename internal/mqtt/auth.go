package mqtt

import (
	"sync"

	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"

	"smarthome/internal/identity"
)

var (
	dummyOnce sync.Once
	dummyVal  string
)

// dummyHash is a password hash no password is checked against for real:
// verifying it costs what verifying a real hash does.
func dummyHash() string {
	dummyOnce.Do(func() {
		h, err := identity.HashPassword(randomString(16))
		if err != nil {
			// Same parameters as HashPassword; verifies nothing useful.
			h = "$argon2id$v=19$m=65536,t=3,p=2$YwfZV6ZU2Re42BqhvpvR+g$OwnxxuBxNUOUnfvWs3SnlUucVfyy97C/hPNaOSJ5Z5o"
		}
		dummyVal = h
	})
	return dummyVal
}

// authHook is the broker's authentication and authorization: every
// connection needs a valid account, and every publish, subscription and
// delivery is checked against the account's ACL.
type authHook struct {
	mochi.HookBase
	b *Broker
}

func (h *authHook) ID() string { return "smarthome-auth" }

func (h *authHook) Provides(b byte) bool {
	switch b {
	case mochi.OnConnect, mochi.OnConnectAuthenticate, mochi.OnACLCheck, mochi.OnPublished, mochi.OnWill:
		return true
	}
	return false
}

// OnConnect caps the keepalive: 0 (no timeout) and anything above
// maxKeepalive become maxKeepalive, so a silent connection cannot live
// forever (MQTT 5 clients are told; others are simply disconnected after
// 1.5 times that without a packet).
func (h *authHook) OnConnect(cl *mochi.Client, _ packets.Packet) error {
	if cl.State.Keepalive == 0 || cl.State.Keepalive > maxKeepalive {
		cl.State.Keepalive = maxKeepalive
		cl.State.ServerKeepalive = true
	}
	return nil
}

func (h *authHook) OnConnectAuthenticate(cl *mochi.Client, pk packets.Packet) bool {
	username := string(pk.Connect.Username)
	if !h.b.authenticate(username, pk.Connect.Password, cl.Net.Remote) {
		h.b.log.Warn("mqtt: authentication failed", "username", username, "remote", cl.Net.Remote)
		return false
	}
	// A Last Will is a publish the broker makes on the client's behalf: the
	// account must be allowed to write its topic.
	if pk.Connect.WillFlag {
		if !allowed(h.b.rulesFor(username), pk.Connect.WillTopic, true) {
			h.b.log.Warn("mqtt: last will refused, topic not writable", "username", username, "topic", pk.Connect.WillTopic)
			return false
		}
		cl.Properties.Will.WillDelayInterval = 0 // no publishing long after the check
	}
	// A client id belongs to one account: another account must neither take
	// over a connected session nor inherit a stored one (subscriptions,
	// queued messages). A stored session of another account is discarded.
	if srv := h.b.server(); srv != nil {
		if old, ok := srv.Clients.Get(cl.ID); ok && string(old.Properties.Username) != username {
			if !old.Closed() {
				h.b.log.Warn("mqtt: client id in use by another account", "username", username, "client_id", cl.ID)
				return false
			}
			wipeSession(srv, old)
		}
	}
	return true
}

// OnWill is called when a Last Will is about to be published: it is
// dropped (the topic cleared; empty topics are never delivered, nor
// retained) if the account may no longer write it.
func (h *authHook) OnWill(cl *mochi.Client, will mochi.Will) (mochi.Will, error) {
	if !allowed(h.b.rulesFor(string(cl.Properties.Username)), will.TopicName, true) {
		return mochi.Will{}, nil
	}
	return will, nil
}

// OnACLCheck is called for publishes (write, concrete topic), for
// subscriptions (read, topic filter) and for each delivery (read, concrete
// topic): a subscription is allowed only if the whole filter lies within
// the account's read patterns, so wildcards cannot reach beyond them.
func (h *authHook) OnACLCheck(cl *mochi.Client, topic string, write bool) bool {
	return allowed(h.b.rulesFor(string(cl.Properties.Username)), topic, write)
}

func (h *authHook) OnPublished(*mochi.Client, packets.Packet) {
	h.b.received.Add(1)
}
