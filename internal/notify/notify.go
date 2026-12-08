// Package notify delivers notifications (Spec TP4 §7): to the in-app
// notification center of each recipient (always) and to further channels
// (Web Push, Telegram) that register themselves. Recipients are resolved
// from users and roles; a message that refers to capabilities reaches only
// recipients who may view all of them.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// Levels.
const (
	LevelInfo     = "info"
	LevelWarning  = "warning"
	LevelCritical = "critical"
)

// Timing rules.
const (
	// DedupeWindow: the same key within it is summarized ("3x").
	DedupeWindow = 10 * time.Minute
	// FlapWindow and FlapLimit: more than FlapLimit sends of one key within
	// FlapWindow trip the flap guard; FlapPause is how long the key is then
	// silent.
	FlapWindow = 15 * time.Minute
	FlapLimit  = 4
	FlapPause  = 30 * time.Minute
	// RepeatEvery and MaxRepeats: a critical message is repeated this often,
	// at most MaxRepeats times, until acknowledged.
	RepeatEvery = 5 * time.Minute
	MaxRepeats  = 6
)

// Errors.
var (
	ErrNotFound     = errors.New("notify: not found")
	ErrNotDeletable = errors.New("notify: critical entry must be acknowledged first")
	ErrBadCursor    = errors.New("notify: invalid cursor")
	ErrInvalid      = errors.New("notify: invalid notification")
	ErrNoRecipients = errors.New("notify: no recipients")
	ErrInvalidPrefs = errors.New("notify: invalid quiet hours")
)

// Notification is what a sender wants delivered.
type Notification struct {
	Level, Title, Body, Key string
	CapabilityIDs           []string
	Recipients              Recipients
	// Channels restricts the delivery outside the app to these channels
	// (Channel.Name; empty: all). The center always gets the message.
	Channels []string
}

// Recipients of a notification: users, roles (their members), recipient
// groups (their users and devices) and/or all enabled people.
type Recipients struct {
	UserIDs, RoleIDs, GroupIDs []string
	AllUsers                   bool
	// Admins selects the enabled administrators (resolved on delivery, so
	// administrators added later are included).
	Admins bool
}

// SendResult says what became of a Send.
type SendResult struct {
	// Delivered are the users whose center got the message (or whose entry
	// it joined).
	Delivered []string
	// Omitted are recipients left out for lacking view right on a referenced
	// capability (logged, never shown to the sender's recipients).
	Omitted []string
	// Devices are the group devices handed to a device channel;
	// Undeliverable those no device channel takes.
	Devices, Undeliverable []string
	// Merged counts entries that summarized the message into an earlier one.
	Merged int
	// Flapping: the key tripped or is in the flap guard's pause; the message
	// was replaced by a summary or dropped.
	Flapping bool
}

// Delivered is a message handed to a channel for one user.
type Delivered struct {
	ID, Level, Title, Body, Key string
	CapabilityIDs               []string
	At                          time.Time
	// Count is the occurrences the entry summarizes; Repeat is 0 for the
	// first delivery and n for the n-th repetition of a critical message.
	Count, Repeat int
}

// Channel delivers a notification to one user outside the app (Web Push,
// Telegram). The center entry exists before Deliver is called; an error is
// logged and does not affect other channels. Deliver may block up to its
// context's timeout (15 s) but is called only from the notifier's single
// delivery worker, never from Send or the repetition timer; a channel need
// not queue on its own. ctx ends at the timeout or when the notifier
// closes. Deliveries are dropped (logged) if the worker's queue is full.
type Channel interface {
	Name() string
	Deliver(ctx context.Context, userID string, n Delivered) error
}

// DeviceChannel delivers a notification to a device of a recipient group
// (later: speakers, displays). Supports says whether it can reach the
// device; Deliver runs on the delivery worker like Channel.Deliver.
type DeviceChannel interface {
	Name() string
	Supports(ctx context.Context, deviceID string) bool
	DeliverDevice(ctx context.Context, deviceID string, n Delivered) error
}

// Event is published on the bus (events.KindNotification) when a user's
// center changed. Entry is the added or updated entry; nil means the read
// or acknowledge state changed (clients reload). Only the WebSocket
// connections of that user may receive it.
type Event struct {
	UserID string
	Entry  *Entry
	Unread int
}

// Users is what the service uses of *identity.Service.
type Users interface {
	GetUser(ctx context.Context, id string) (identity.User, error)
	ListUsers(ctx context.Context) ([]identity.User, error)
}

// Access is what the service uses of *devices.Registry.
type Access interface {
	CapabilityLevel(ctx context.Context, a policy.Actor, capID string) (policy.Level, error)
}

// Timer is a started timer of a Clock.
type Timer interface{ Stop() bool }

// Clock is the service's time source (replaced in tests).
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
}

type realClock struct{}

func (realClock) Now() time.Time                            { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// Config configures a Notifier. DB, Users, Access and Bus are required;
// Clock defaults to the wall clock, Location (the zone of quiet hours) to
// the system's.
type Config struct {
	DB    *store.DB
	Users Users
	// DeliveryQueue is how many channel deliveries may wait for the worker
	// (default 256); more are dropped, the center entry exists anyway.
	DeliveryQueue int
	Access        Access
	Bus           *events.Bus
	Clock         Clock
	Location      func() *time.Location
}

// Notifier is the notification service.
type Notifier struct {
	cfg   Config
	db    *db
	flaps flapGuard

	chMu     sync.RWMutex
	channels []Channel
	devChans []DeviceChannel
	disp     *dispatcher

	// afterNextRepeat, if set (tests only), runs in armRepeat right after the
	// next due repetition was read.
	afterNextRepeat func()

	repeatMu sync.Mutex // serializes runRepeats
	timerMu  sync.Mutex
	timer    Timer
	closed   bool
}

// New returns a Notifier. Call Start to resume the repetitions of critical
// messages that were pending at the last stop.
func New(cfg Config) *Notifier {
	if cfg.Clock == nil {
		cfg.Clock = realClock{}
	}
	if cfg.Location == nil {
		cfg.Location = func() *time.Location { return time.Local }
	}
	n := &Notifier{cfg: cfg, db: &db{cfg.DB}, flaps: flapGuard{keys: map[string]*flapState{}}}
	n.disp = newDispatcher(cfg.DeliveryQueue, n.deliver)
	return n
}

// RegisterDeviceChannel adds a channel for group devices.
func (n *Notifier) RegisterDeviceChannel(c DeviceChannel) {
	n.chMu.Lock()
	n.devChans = append(n.devChans, c)
	n.chMu.Unlock()
}

// ChannelNames lists the registered channels (users' and devices'), sorted.
func (n *Notifier) ChannelNames() []string {
	n.chMu.RLock()
	defer n.chMu.RUnlock()
	out := []string{}
	for _, c := range n.channels {
		out = append(out, c.Name())
	}
	for _, c := range n.devChans {
		if !slices.Contains(out, c.Name()) {
			out = append(out, c.Name())
		}
	}
	slices.Sort(out)
	return out
}

// RegisterChannel adds a delivery channel (Web Push, Telegram).
func (n *Notifier) RegisterChannel(c Channel) {
	n.chMu.Lock()
	n.channels = append(n.channels, c)
	n.chMu.Unlock()
}

func (n *Notifier) publish(userID string, e *Entry) {
	if n.cfg.Bus == nil {
		return
	}
	unread, err := n.db.unread(context.Background(), userID)
	if err != nil {
		slog.Warn("notify: unread count", "err", err)
	}
	n.cfg.Bus.Publish(events.Event{Kind: events.KindNotification, Payload: Event{UserID: userID, Entry: e, Unread: unread}})
}

// message is a notification with texts per locale (the flap summary is
// generated; everything else has one text).
type message struct {
	Notification
	texts func(locale string) (title, body string)
}

func (m message) render(locale string) (string, string) {
	if m.texts != nil {
		return m.texts(locale)
	}
	return m.Title, m.Body
}

func validLevel(l string) bool { return l == LevelInfo || l == LevelWarning || l == LevelCritical }

// Send delivers msg; origin names the sender ("automation:<id>") for logs
// and the flap guard. It fails with ErrNoRecipients if the recipients
// resolve to nobody; people left out for lacking view right are no error
// (see SendResult.Omitted).
func (n *Notifier) Send(ctx context.Context, msg Notification, origin string) (SendResult, error) {
	if msg.Level == "" {
		msg.Level = LevelInfo
	}
	if !validLevel(msg.Level) || msg.Title == "" {
		return SendResult{}, fmt.Errorf("%w: level %q, title required", ErrInvalid, msg.Level)
	}
	now := n.cfg.Clock.Now()
	m := message{Notification: msg}
	var res SendResult
	if msg.Key != "" && msg.Level != LevelCritical { // a critical message is never silenced
		switch n.flaps.note(origin+"\x00"+msg.Key, now) {
		case flapPaused:
			slog.Info("notify: key paused by flap guard", "origin", origin, "key", msg.Key)
			return SendResult{Flapping: true}, nil
		case flapTripped:
			slog.Warn("notify: key flapping, summarizing", "origin", origin, "key", msg.Key)
			m = flapSummary(msg)
			res.Flapping = true
		}
	}
	users, devices, err := n.resolve(ctx, m.Recipients)
	if err != nil {
		return res, err
	}
	if len(users) == 0 && len(devices) == 0 {
		return res, ErrNoRecipients
	}
	n.toDevices(ctx, devices, m, now, &res)
	for _, u := range users {
		ok, err := n.mayViewAll(ctx, u.ID, m.CapabilityIDs)
		if err != nil {
			return res, err
		}
		if !ok {
			res.Omitted = append(res.Omitted, u.ID)
			slog.Info("notify: recipient lacks view right, omitted", "origin", origin, "user", u.ID, "key", m.Key)
			continue
		}
		merged, err := n.deliverTo(ctx, u, m, now)
		if err != nil {
			return res, err
		}
		res.Delivered = append(res.Delivered, u.ID)
		if merged {
			res.Merged++
		}
	}
	if m.Level == LevelCritical {
		n.armRepeat()
	}
	return res, nil
}

// mayViewAll reports whether the user may view every capability. A
// capability that no longer exists is skipped; one that cannot be checked
// (any other error) counts as not viewable.
func (n *Notifier) mayViewAll(ctx context.Context, userID string, caps []string) (bool, error) {
	ok, err := n.viewCheck(ctx, userID, caps)
	if err != nil {
		// A failure: fail closed.
		slog.Warn("notify: capability not checkable, treated as not viewable", "user", userID, "err", err)
		return false, nil
	}
	return ok, nil
}

// viewCheck is mayViewAll that returns a failed check as error (ok false)
// instead of deciding it.
func (n *Notifier) viewCheck(ctx context.Context, userID string, caps []string) (bool, error) {
	a := policy.Actor{Kind: policy.ActorUser, UserID: userID}
	for _, c := range caps {
		lv, err := n.cfg.Access.CapabilityLevel(ctx, a, c)
		switch {
		case err == nil:
			if lv < policy.LevelView {
				return false, nil
			}
		case errors.Is(err, devices.ErrNotFound), errors.Is(err, identity.ErrNotFound):
			// A capability that no longer exists (definitively not found)
			// cannot be viewed by anyone and does not restrict the others.
			continue
		default:
			return false, fmt.Errorf("capability %s: %w", c, err)
		}
	}
	return true, nil
}

// resolve turns recipients into enabled people, sorted by ID, and the
// devices of the recipient groups (sorted, without duplicates).
func (n *Notifier) resolve(ctx context.Context, r Recipients) ([]identity.User, []string, error) {
	groupUsers, devices, err := n.groupMembers(ctx, r.GroupIDs)
	if err != nil {
		return nil, nil, err
	}
	all, err := n.cfg.Users.ListUsers(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out []identity.User
	for _, u := range all {
		if u.Disabled || u.Kind != identity.KindPerson {
			continue
		}
		if r.AllUsers || (r.Admins && u.IsAdmin) || slices.Contains(r.UserIDs, u.ID) || slices.Contains(groupUsers, u.ID) ||
			slices.ContainsFunc(u.RoleIDs, func(id string) bool { return slices.Contains(r.RoleIDs, id) }) {
			out = append(out, u)
		}
	}
	slices.SortFunc(out, func(a, b identity.User) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	return out, devices, nil
}

// deliverTo stores the message in the user's center, tells their open
// connections and, for a new entry, hands it to the channels (not during
// quiet hours unless critical). A merged occurrence is no new delivery.
func (n *Notifier) deliverTo(ctx context.Context, u identity.User, m message, now time.Time) (merged bool, err error) {
	title, body := m.render(u.Locale)
	var firstRepeat *time.Time
	if m.Level == LevelCritical {
		t := now.Add(RepeatEvery)
		firstRepeat = &t
	}
	e, first, err := n.db.upsert(ctx, u.ID, m.Level, title, body, m.Key, m.CapabilityIDs, m.Channels, now, DedupeWindow, firstRepeat)
	if err != nil {
		return false, err
	}
	n.publish(u.ID, &e)
	if !first {
		return true, nil
	}
	quiet, err := n.quiet(ctx, u.ID, now)
	if err != nil {
		slog.Warn("notify: quiet hours unreadable, not quiet", "user", u.ID, "err", err)
	}
	if quiet && m.Level != LevelCritical {
		return false, nil
	}
	n.toChannels(u.ID, e, 0)
	return false, nil
}

// toChannels queues the delivery of an entry to the channels; it never
// blocks (see dispatcher).
func (n *Notifier) toChannels(userID string, e Entry, repeat int) {
	n.disp.enqueue(delivery{userID: userID, channels: e.channels, d: Delivered{ID: e.ID, Level: e.Level, Title: e.Title, Body: e.Body,
		Key: e.Key, CapabilityIDs: e.CapabilityIDs, At: e.LastAt, Count: e.Count, Repeat: repeat}})
}

// toDevices queues the delivery to the group devices a device channel
// reaches (respecting the channel selection); the others are recorded as
// undeliverable. Devices have no center and no quiet hours. A message that
// names capabilities goes to no device (no viewer whose rights apply).
func (n *Notifier) toDevices(ctx context.Context, devices []string, m message, now time.Time, res *SendResult) {
	if len(devices) == 0 {
		return
	}
	if len(m.CapabilityIDs) > 0 {
		res.Undeliverable = append(res.Undeliverable, devices...)
		slog.Info("notify: message about capabilities not sent to devices", "devices", len(devices), "key", m.Key)
		return
	}
	n.chMu.RLock()
	chans := append([]DeviceChannel(nil), n.devChans...)
	n.chMu.RUnlock()
	title, body := m.render("")
	for _, id := range devices {
		reached := false
		for _, c := range chans {
			if (len(m.Channels) == 0 || slices.Contains(m.Channels, c.Name())) && c.Supports(ctx, id) {
				reached = true
				break
			}
		}
		if !reached {
			res.Undeliverable = append(res.Undeliverable, id)
			continue
		}
		res.Devices = append(res.Devices, id)
		n.disp.enqueue(delivery{deviceID: id, channels: m.Channels, d: Delivered{Level: m.Level, Title: title, Body: body, Key: m.Key, At: now, Count: 1}})
	}
}
