package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

// mqttHandlers are the callbacks of an mqttConn. OnMessage runs on one
// goroutine in the order messages arrive; it must not publish and wait.
type mqttHandlers struct {
	OnMessage func(topic string, payload []byte, retained bool)
	// OnUp runs after every (re)connect once the subscription is in place,
	// OnDown when an established connection is lost.
	OnUp, OnDown func()
	Logf         func(level, format string, args ...any)
}

// mqttConn is an MQTT client that connects (and reconnects) in the
// background and subscribes to <base>/#.
type mqttConn struct {
	c paho.Client
}

// publishTimeout bounds how long a command waits for the broker.
const publishTimeout = 5 * time.Second

// dialMQTT starts connecting; it does not wait, so the plugin works (and
// reports ready) while the broker is still unreachable.
func dialMQTT(conn connection, h mqttHandlers) *mqttConn {
	topic := conn.Base + "/#"
	logf := h.Logf
	if logf == nil {
		logf = func(string, string, ...any) {}
	}
	o := paho.NewClientOptions().AddBroker(conn.URL).SetClientID(clientID()).
		SetCleanSession(true).SetAutoReconnect(true).SetConnectRetry(true).
		SetConnectRetryInterval(2 * time.Second).SetMaxReconnectInterval(30 * time.Second).
		SetKeepAlive(30 * time.Second).SetPingTimeout(10 * time.Second).SetConnectTimeout(10 * time.Second)
	if conn.Username != "" {
		o.SetUsername(conn.Username).SetPassword(conn.Password)
	}
	o.SetConnectionLostHandler(func(_ paho.Client, err error) {
		logf("warn", "MQTT connection lost: %v", err)
		if h.OnDown != nil {
			h.OnDown()
		}
	})
	o.SetOnConnectHandler(func(c paho.Client) {
		// Subscribing is asynchronous: paho must not be blocked inside the
		// handler.
		tok := c.Subscribe(topic, 1, func(_ paho.Client, m paho.Message) {
			h.OnMessage(m.Topic(), m.Payload(), m.Retained())
		})
		go func() {
			if !tok.WaitTimeout(10*time.Second) || tok.Error() != nil {
				logf("error", "MQTT subscription to %s failed", topic)
				return
			}
			if st, ok := tok.(*paho.SubscribeToken); ok && st.Result()[topic] == 0x80 {
				logf("error", "MQTT subscription to %s was refused by the broker (check the account's permissions)", topic)
				return
			}
			if h.OnUp != nil {
				h.OnUp()
			}
		}()
	})
	m := &mqttConn{c: paho.NewClient(o)}
	m.c.Connect() // result arrives via the handlers; ConnectRetry keeps trying
	return m
}

func clientID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "smarthome-zigbee-" + hex.EncodeToString(b)
}

// Publish sends a message (QoS 1, not retained) and waits for the broker.
func (m *mqttConn) Publish(topic string, payload []byte) error {
	if !m.c.IsConnectionOpen() {
		return errors.New("MQTT not connected")
	}
	tok := m.c.Publish(topic, 1, false, payload)
	if !tok.WaitTimeout(publishTimeout) {
		return errors.New("MQTT publish timed out")
	}
	if err := tok.Error(); err != nil {
		return fmt.Errorf("MQTT publish: %w", err)
	}
	return nil
}

// Close disconnects and stops reconnecting.
func (m *mqttConn) Close() {
	m.c.Disconnect(250)
}
