// Package mobile is the core's own device source "mobile_app" (plugin ID
// devices.MobileAppPluginID): every iPhone that registered the HomeSphere
// app is a device of its user whose location, zone and battery the app
// reports. Because these are ordinary devices (presence, zone, battery and
// connectivity capabilities), rights, dashboards, the WebSocket and
// automations treat them like any other device.
//
// The package owns what is specific to the app: the device token (only its
// SHA-256 is stored, the token itself leaves the core once, in the response
// of the registration), the zone logic and the freshness of the reports.
// It lives next to helpers (the other core-owned source) rather than in
// internal/api so the HTTP layer stays a thin adapter and the logic is
// testable without it.
package mobile

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"smarthome/internal/devices"
	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// Errors of the service; the API maps them to 400, 401, 404 and 409.
var (
	ErrInvalid      = errors.New("mobile: invalid")
	ErrNotFound     = errors.New("mobile: not found")
	ErrInvalidToken = errors.New("mobile: token invalid")
	// ErrLimit: the user has the maximum number of devices.
	ErrLimit = errors.New("mobile: too many devices")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Settings and limits.
const (
	// SettingReportInterval is how often (seconds) the app is asked to report
	// at the latest; a device is offline after three times that without a
	// report.
	SettingReportInterval = "mobile.report_interval_s"
	// SettingHomeMigrated marks that the former home of the settings was
	// turned into a primary Bereich (MigrateHome ran). It is set once and
	// not meant to be edited.
	SettingHomeMigrated = "mobile.home_migrated"
	// DefaultReportIntervalS is the default of SettingReportInterval.
	DefaultReportIntervalS = 900
	// MaxDevicesPerUser bounds the registrations of one user.
	MaxDevicesPerUser = 20

	// TokenPrefix starts every device token ("shm_": HomeSphere mobile).
	// API tokens of users start with "sh_", so the two never collide.
	TokenPrefix = "shm_"
	tokenBytes  = 32
	tokenLen    = len(TokenPrefix) + 43 // 32 bytes in unpadded base64url

	// offlineFactor: no report for this many report intervals means offline.
	offlineFactor = 3
	// maxFutureSkew is how far ahead of the core's clock a position may be.
	maxFutureSkew = 5 * time.Minute

	maxNameLen    = 64
	maxModelLen   = 64
	maxVersionLen = 32

	sweepEvery = time.Minute
)

// RegisterSettings declares the settings of the package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingHomeMigrated, false)
	s.Register(SettingReportInterval, DefaultReportIntervalS, func(v any) error {
		if x, ok := v.(int); !ok || x < 60 || x > 86400 {
			return errors.New("must be between 60 and 86400")
		}
		return nil
	})
}

// registry is what the service uses of *devices.Registry (an interface so
// tests can inject failures).
type registry interface {
	UpsertFromPlugin(ctx context.Context, pluginID string, d devices.PluginDevice) error
	RemoveFromPlugin(ctx context.Context, pluginID, externalDeviceID string) error
	ApplyStateFromPlugin(ctx context.Context, pluginID, extCapID string, avail devices.Availability, reason string, reported json.RawMessage, at time.Time) error
	ApplyStatesFromPlugin(ctx context.Context, pluginID string, updates []devices.PluginStateUpdate) ([]error, error)
	CapabilityBySource(ctx context.Context, pluginID, extCapID string) (string, error)
	GetCapability(ctx context.Context, id string) (devices.Capability, error)
	UpdateDevice(ctx context.Context, id string, p devices.DevicePatch) error
	DeviceSources(ctx context.Context) (map[string][]devices.DeviceSource, error)
	ListZones(ctx context.Context) ([]devices.Zone, error)
	CreateZone(ctx context.Context, in devices.ZoneInput) (devices.Zone, error)
	UpdateZone(ctx context.Context, id string, p devices.ZonePatch) error
}

// grantStore is what the service uses of *policy.Store.
type grantStore interface {
	Create(ctx context.Context, g policy.Grant) (policy.Grant, error)
}

// Device is a registered app installation.
type Device struct {
	ID, UserID, AppID, Name, Model, OSVersion, AppVersion string
	// ZoneID is the zone of the last used position: "" (none yet),
	// AwayZoneID or the ID of a Bereich (HomeZoneID only in rows written
	// before the primary zone existed; MigrateHome rewrites them).
	ZoneID     string
	LocationAt *time.Time // the newest position used
	ReportedAt *time.Time // the core's time of the last report
	CreatedAt  time.Time
}

// Service keeps the mobile devices and their registry devices.
type Service struct {
	db       *store.DB
	reg      registry
	grants   grantStore
	settings *settings.Service
	// Locale returns the system language ("de" or "en"); nil means "de".
	Locale func(ctx context.Context) string
	// Presence, if set, is told after a phone was registered so that the
	// phone counts for its user's presence (internal/helpers). Removing the
	// phone needs no call: its presence capability goes with the device.
	Presence interface {
		EnsureUserPresence(ctx context.Context, userID string) error
	}
	now func() time.Time

	// mu serializes reports, registrations, removals and the sweep: the zone
	// decision of a report depends on the stored zone of the one before.
	mu       sync.Mutex
	specs    map[string]string // device ID -> JSON of the spec last reported
	offline  map[string]bool   // device ID -> connectivity reported offline
	cancel   context.CancelFunc
	sweeping sync.WaitGroup
}

// New creates the service. Call Start once the registry is usable and Close
// when done.
func New(db *store.DB, reg *devices.Registry, grants *policy.Store, st *settings.Service) *Service {
	return &Service{db: db, reg: reg, grants: grants, settings: st, now: time.Now,
		specs: map[string]string{}, offline: map[string]bool{}}
}

func (s *Service) locale(ctx context.Context) string {
	if s.Locale != nil {
		if l := s.Locale(ctx); l == "de" || l == "en" {
			return l
		}
	}
	return "de"
}

// ReportInterval is the interval the app is told to report at the latest.
func (s *Service) ReportInterval(ctx context.Context) time.Duration {
	n, err := s.settings.GetInt(ctx, SettingReportInterval)
	if err != nil || n < 60 {
		if err != nil {
			slog.Warn("mobile: report interval unreadable, using default", "err", err)
		}
		n = DefaultReportIntervalS
	}
	return time.Duration(n) * time.Second
}

// StartBusyBudget is how long Start keeps trying while the database is busy.
var StartBusyBudget = 2 * time.Minute

// Start removes registry devices whose registration is gone (a user was
// deleted), reports every device's spec to the registry again (names and
// labels follow the system language and the code) and starts the
// connectivity check. States are persisted by the registry and stay.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A cold start writes a lot at once; SQLITE_BUSY must not end the core.
	// Reconcile and the spec reports are repeatable.
	var list []Device
	err := store.RetryBusy(ctx, StartBusyBudget, func(ctx context.Context) error {
		// First: the former home of the settings becomes a primary Bereich
		// (once), before any zone is read.
		if err := s.migrateHomeLocked(ctx); err != nil {
			return err
		}
		if err := s.reconcileLocked(ctx); err != nil {
			return err
		}
		var err error
		if list, err = s.list(ctx, ""); err != nil {
			return err
		}
		zones, err := s.zones(ctx)
		if err != nil {
			return err
		}
		for _, d := range list {
			if err := s.syncSpecLocked(ctx, d, zones); err != nil {
				return fmt.Errorf("mobile: report device %s: %w", d.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	rctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.sweeping.Go(func() { s.run(rctx) })
	slog.Info("mobile devices started", "devices", len(list))
	return nil
}

// Close stops the connectivity check.
func (s *Service) Close() {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.sweeping.Wait()
}

// Reconcile removes the registry devices of registrations that no longer
// exist (after a user was deleted, the foreign key took the rows).
func (s *Service) Reconcile(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reconcileLocked(ctx)
}

func (s *Service) reconcileLocked(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM mobile_devices`)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		known[id] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	sources, err := s.reg.DeviceSources(ctx)
	if err != nil {
		return err
	}
	for _, list := range sources {
		for _, src := range list {
			if src.PluginID != devices.MobileAppPluginID || known[src.ExternalID] {
				continue
			}
			if err := s.reg.RemoveFromPlugin(ctx, devices.MobileAppPluginID, src.ExternalID); err != nil && !errors.Is(err, devices.ErrNotFound) {
				return err
			}
		}
	}
	for id := range s.specs {
		if !known[id] {
			delete(s.specs, id)
			delete(s.offline, id)
		}
	}
	return nil
}

// Tokens.

func newToken() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Authenticate resolves a device token to its device. A token that is
// malformed, unknown or revoked (the device was removed, or registered
// again) is ErrInvalidToken.
func (s *Service) Authenticate(ctx context.Context, token string) (Device, error) {
	if len(token) != tokenLen || !strings.HasPrefix(token, TokenPrefix) {
		return Device{}, ErrInvalidToken
	}
	d, err := scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM mobile_devices WHERE token_hash = ?`, hashToken(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrInvalidToken
	}
	return d, err
}

// Storage.

const deviceCols = `id, user_id, app_id, name, model, os_version, app_version, zone_id, location_at, reported_at, created_at`

type rowScanner interface{ Scan(...any) error }

func scanDevice(sc rowScanner) (Device, error) {
	var d Device
	var locAt, repAt sql.NullString
	var created string
	if err := sc.Scan(&d.ID, &d.UserID, &d.AppID, &d.Name, &d.Model, &d.OSVersion, &d.AppVersion, &d.ZoneID, &locAt, &repAt, &created); err != nil {
		return Device{}, err
	}
	for _, p := range []struct {
		in  sql.NullString
		out **time.Time
	}{{locAt, &d.LocationAt}, {repAt, &d.ReportedAt}} {
		if p.in.Valid {
			t, err := store.ParseTime(p.in.String)
			if err != nil {
				return Device{}, fmt.Errorf("mobile: device %s: bad time: %w", d.ID, err)
			}
			*p.out = &t
		}
	}
	t, err := store.ParseTime(created)
	if err != nil {
		return Device{}, fmt.Errorf("mobile: device %s: bad created_at: %w", d.ID, err)
	}
	d.CreatedAt = t
	return d, nil
}

// Get returns a device (ErrNotFound if unknown).
func (s *Service) Get(ctx context.Context, id string) (Device, error) {
	d, err := scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM mobile_devices WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	return d, err
}

// ListForUser returns the devices of a user by name, then ID.
func (s *Service) ListForUser(ctx context.Context, userID string) ([]Device, error) {
	return s.list(ctx, `WHERE user_id = ?`, userID)
}

func (s *Service) list(ctx context.Context, where string, args ...any) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deviceCols+` FROM mobile_devices `+where+` ORDER BY name COLLATE NOCASE, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Zones.

// Zones returns what the app watches: the Bereiche with a location, the
// primary one first, then by name.
func (s *Service) Zones(ctx context.Context) ([]Zone, error) { return s.zones(ctx) }

func (s *Service) zones(ctx context.Context) ([]Zone, error) {
	list, err := s.reg.ListZones(ctx) // primary first, then by name
	if err != nil {
		return nil, err
	}
	out := []Zone{}
	for _, z := range list {
		if z.Latitude == nil || z.Longitude == nil {
			continue
		}
		r := devices.DefaultZoneRadius
		if z.RadiusM != nil {
			r = *z.RadiusM
		}
		out = append(out, Zone{ID: z.ID, Name: z.Name, Latitude: *z.Latitude, Longitude: *z.Longitude, RadiusM: r,
			Home: z.IsHome || z.IsPrimary, Primary: z.IsPrimary})
	}
	return out, nil
}

// primaryZone returns the ID of the primary zone ("" without one).
func primaryZone(zones []Zone) string {
	for _, z := range zones {
		if z.Primary {
			return z.ID
		}
	}
	return ""
}

// CanonicalZone maps a stored zone to the ID it has now: the old alias
// HomeZoneID means the primary zone.
func CanonicalZone(zone string, zones []Zone) string {
	if zone == HomeZoneID {
		if id := primaryZone(zones); id != "" {
			return id
		}
	}
	return zone
}

// ZoneValue is what the zone capability reports for a zone: HomeZoneID for
// the primary zone (the stable value rules compare with), else the zone ID
// ("away" and the IDs of the other Bereiche).
func ZoneValue(zone string, zones []Zone) string {
	if zone != "" && zone == primaryZone(zones) {
		return HomeZoneID
	}
	return zone
}

// Registration.

// RegisterInput is the body of a registration.
type RegisterInput struct {
	Name       string `json:"name"`
	Model      string `json:"model"`
	OSVersion  string `json:"os_version"`
	AppVersion string `json:"app_version"`
	AppID      string `json:"app_id"`
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// text trims s and checks it is printable and 1..max (min 1 if required)
// characters.
func text(field, s string, max int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" && required {
		return "", invalid("%s required", field)
	}
	if utf8.RuneCountInString(s) > max || !utf8.ValidString(s) {
		return "", invalid("%s must be at most %d characters", field, max)
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", invalid("%s must not contain control characters", field)
		}
	}
	return s, nil
}

func (in RegisterInput) clean() (RegisterInput, error) {
	var err error
	out := RegisterInput{}
	if out.Name, err = text("name", in.Name, maxNameLen, true); err != nil {
		return out, err
	}
	if out.Model, err = text("model", in.Model, maxModelLen, false); err != nil {
		return out, err
	}
	if out.OSVersion, err = text("os_version", in.OSVersion, maxVersionLen, false); err != nil {
		return out, err
	}
	if out.AppVersion, err = text("app_version", in.AppVersion, maxVersionLen, false); err != nil {
		return out, err
	}
	out.AppID = strings.ToLower(strings.TrimSpace(in.AppID))
	if !uuidRe.MatchString(out.AppID) {
		return out, invalid("app_id must be a UUID")
	}
	return out, nil
}

// Registered is the result of a registration. Token is the device token in
// plain text: it exists only here.
type Registered struct {
	Device Device
	Token  string
	// Rotated: the app was registered before; its old token no longer works.
	Rotated bool
}

// Register makes the app installation app_id a device of the user. The same
// app_id of the same user again is the same device with a new token (the old
// one stops working); a new one needs a free place (MaxDevicesPerUser).
func (s *Service) Register(ctx context.Context, userID string, in RegisterInput) (Registered, error) {
	in, err := in.clean()
	if err != nil {
		return Registered{}, err
	}
	token, err := newToken()
	if err != nil {
		return Registered{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	zones, err := s.zones(ctx)
	if err != nil {
		return Registered{}, err
	}
	var id string
	err = s.db.QueryRowContext(ctx, `SELECT id FROM mobile_devices WHERE user_id = ? AND app_id = ?`, userID, in.AppID).Scan(&id)
	switch {
	case err == nil:
		return s.reregister(ctx, id, in, token, zones)
	case !errors.Is(err, sql.ErrNoRows):
		return Registered{}, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM mobile_devices WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return Registered{}, err
	}
	if n >= MaxDevicesPerUser {
		return Registered{}, ErrLimit
	}
	d := Device{ID: ids.New(), UserID: userID, AppID: in.AppID, Name: in.Name, Model: in.Model,
		OSVersion: in.OSVersion, AppVersion: in.AppVersion, CreatedAt: s.now().UTC()}
	// The registry device first: a failure leaves no row (and so no token)
	// behind; the device it may have created is removed again.
	if err := s.syncSpecLocked(ctx, d, zones); err != nil {
		s.forgetRegistry(ctx, d.ID)
		return Registered{}, err
	}
	if err := s.setupDevice(ctx, d); err != nil {
		s.forgetRegistry(ctx, d.ID)
		return Registered{}, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO mobile_devices (id, user_id, app_id, name, model, os_version, app_version, token_hash, created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`, d.ID, userID, d.AppID, d.Name, d.Model, d.OSVersion, d.AppVersion, hashToken(token), store.FormatTime(d.CreatedAt))
	if err != nil {
		s.forgetRegistry(ctx, d.ID)
		return Registered{}, err
	}
	s.assignPresence(ctx, userID)
	return Registered{Device: d, Token: token}, nil
}

// assignPresence makes the phones of the user a source of the user's
// presence. A failure is logged only: the registration is done, and the
// periodic resync of the presence picks the phone up.
func (s *Service) assignPresence(ctx context.Context, userID string) {
	if s.Presence == nil {
		return
	}
	if err := s.Presence.EnsureUserPresence(ctx, userID); err != nil {
		slog.Warn("mobile: assign phone to the presence of its user failed", "user", userID, "err", err)
	}
}

// reregister gives an existing device a new token and the data of the
// registration (name, model and versions follow the app).
func (s *Service) reregister(ctx context.Context, id string, in RegisterInput, token string, zones []Zone) (Registered, error) {
	d, err := s.Get(ctx, id)
	if err != nil {
		return Registered{}, err
	}
	d.Name, d.Model, d.OSVersion, d.AppVersion = in.Name, in.Model, in.OSVersion, in.AppVersion
	if err := s.syncSpecLocked(ctx, d, zones); err != nil {
		return Registered{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE mobile_devices SET name = ?, model = ?, os_version = ?, app_version = ?, token_hash = ? WHERE id = ?`,
		d.Name, d.Model, d.OSVersion, d.AppVersion, hashToken(token), id); err != nil {
		return Registered{}, err
	}
	s.assignPresence(ctx, d.UserID)
	return Registered{Device: d, Token: token, Rotated: true}, nil
}

// setupDevice makes the registry device of a new registration a phone and
// lets its owner see it (view; the owner needs no more: nothing here can be
// commanded). Other users get nothing until an administrator grants it.
func (s *Service) setupDevice(ctx context.Context, d Device) error {
	capID, err := s.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(d.ID, KeyPresence))
	if err != nil {
		return err
	}
	c, err := s.reg.GetCapability(ctx, capID)
	if err != nil {
		return err
	}
	phone := "phone"
	if err := s.reg.UpdateDevice(ctx, c.DeviceID, devices.DevicePatch{Category: &phone}); err != nil {
		return err
	}
	_, err = s.grants.Create(ctx, policy.Grant{UserID: d.UserID, Target: policy.TargetDevice, TargetID: c.DeviceID, Level: policy.LevelView})
	return err
}

func (s *Service) forgetRegistry(ctx context.Context, id string) {
	delete(s.specs, id)
	if err := s.reg.RemoveFromPlugin(ctx, devices.MobileAppPluginID, id); err != nil && !errors.Is(err, devices.ErrNotFound) {
		slog.Error("mobile: remove registry device failed", "device", id, "err", err)
	}
}

// syncSpecLocked reports the device's capabilities to the registry unless
// they are as they were last reported.
func (s *Service) syncSpecLocked(ctx context.Context, d Device, zones []Zone) error {
	spec := deviceSpec(d, zones, s.locale(ctx))
	b, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	if s.specs[d.ID] == string(b) {
		return nil
	}
	if err := s.reg.UpsertFromPlugin(ctx, devices.MobileAppPluginID, spec); err != nil {
		return err
	}
	s.specs[d.ID] = string(b)
	return nil
}

// Removal.

// Remove deletes a device: its token stops working at once, its registry
// device and the rights on it go (ErrNotFound if unknown).
func (s *Service) Remove(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.ExecContext(ctx, `DELETE FROM mobile_devices WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	delete(s.specs, id)
	delete(s.offline, id)
	if err := s.reg.RemoveFromPlugin(ctx, devices.MobileAppPluginID, id); err != nil && !errors.Is(err, devices.ErrNotFound) {
		return err
	}
	return nil
}

// RemoveByCoreDevice deletes the registrations behind a registry device
// that is about to be deleted by an administrator (the tokens must not
// outlive the device). The registry device itself is left to the caller.
// It returns the names of the removed devices.
func (s *Service) RemoveByCoreDevice(ctx context.Context, coreDeviceID string) ([]string, error) {
	sources, err := s.reg.DeviceSources(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var names []string
	for _, src := range sources[coreDeviceID] {
		if src.PluginID != devices.MobileAppPluginID {
			continue
		}
		var name string
		err := s.db.QueryRowContext(ctx, `SELECT name FROM mobile_devices WHERE id = ?`, src.ExternalID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM mobile_devices WHERE id = ?`, src.ExternalID); err != nil {
			return nil, err
		}
		delete(s.specs, src.ExternalID)
		delete(s.offline, src.ExternalID)
		names = append(names, name)
	}
	return names, nil
}

// Reports.

// Location is a position of a report. The pointers are required (a missing
// field is invalid) except AccuracyM: without it the position is shown but
// never changes the zone.
type Location struct {
	Latitude  *float64   `json:"latitude"`
	Longitude *float64   `json:"longitude"`
	AccuracyM *float64   `json:"accuracy_m"`
	Timestamp *time.Time `json:"timestamp"`
}

// Battery is the battery of a report; at least one field is needed.
type Battery struct {
	Level *float64 `json:"level"`
	State string   `json:"state"`
}

// ReportInput is the body of a report; every part is optional.
type ReportInput struct {
	Location   *Location `json:"location"`
	Battery    *Battery  `json:"battery"`
	AppVersion string    `json:"app_version"`
	OSVersion  string    `json:"os_version"`
}

func (in *ReportInput) validate(now time.Time) error {
	if l := in.Location; l != nil {
		if l.Latitude == nil || l.Longitude == nil || l.Timestamp == nil {
			return invalid("location needs latitude, longitude and timestamp")
		}
		if lat := *l.Latitude; !(lat >= -90 && lat <= 90) {
			return invalid("latitude must be between -90 and 90")
		}
		if lon := *l.Longitude; !(lon >= -180 && lon <= 180) {
			return invalid("longitude must be between -180 and 180")
		}
		if l.AccuracyM != nil && !(*l.AccuracyM >= 0 && *l.AccuracyM <= 1e7) {
			return invalid("accuracy_m must be between 0 and 10000000")
		}
		if l.Timestamp.After(now.Add(maxFutureSkew)) {
			return invalid("timestamp is in the future")
		}
	}
	if b := in.Battery; b != nil {
		if b.Level == nil && b.State == "" {
			return invalid("battery needs level or state")
		}
		if b.Level != nil && !(*b.Level >= 0 && *b.Level <= 100) {
			return invalid("battery level must be between 0 and 100")
		}
		if b.State != "" && !validBatteryState(b.State) {
			return invalid("battery state must be one of charging, full, unplugged, unknown")
		}
	}
	return nil
}

// ReportResult is what the app learns from a report.
type ReportResult struct {
	Zones           []Zone
	ReportIntervalS int
}

// Report takes a report of the device id: the position decides the zone
// (zone, presence and location capabilities), the battery sets its
// capabilities, and every report sets the last report and marks the device
// reachable. A position not newer than the last used one is ignored (the
// rest of the report still counts).
func (s *Service) Report(ctx context.Context, id string, in ReportInput) (ReportResult, error) {
	now := s.now()
	if err := in.validate(now); err != nil {
		return ReportResult{}, err
	}
	if in.AppVersion != "" {
		v, err := text("app_version", in.AppVersion, maxVersionLen, false)
		if err != nil {
			return ReportResult{}, err
		}
		in.AppVersion = v
	}
	if in.OSVersion != "" {
		v, err := text("os_version", in.OSVersion, maxVersionLen, false)
		if err != nil {
			return ReportResult{}, err
		}
		in.OSVersion = v
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.Get(ctx, id)
	if err != nil {
		return ReportResult{}, err
	}
	zones, err := s.zones(ctx)
	if err != nil {
		return ReportResult{}, err
	}
	if in.AppVersion != "" {
		d.AppVersion = in.AppVersion
	}
	if in.OSVersion != "" {
		d.OSVersion = in.OSVersion
	}
	// The capabilities exist and are named as the system language and the
	// zones ask (a device whose last report predates a change is brought up).
	if err := s.syncSpecLocked(ctx, d, zones); err != nil {
		return ReportResult{}, err
	}
	apply := func(key string, avail devices.Availability, reason string, state json.RawMessage) error {
		return s.reg.ApplyStateFromPlugin(ctx, devices.MobileAppPluginID, extID(id, key), avail, reason, state, now)
	}
	if l := in.Location; l != nil && (d.LocationAt == nil || l.Timestamp.After(*d.LocationAt)) {
		accuracy := float64(MaxAccuracyM + 1) // unknown: no zone change
		if l.AccuracyM != nil {
			accuracy = *l.AccuracyM
		}
		zone := ResolveZone(CanonicalZone(d.ZoneID, zones), *l.Latitude, *l.Longitude, accuracy, zones)
		if err := apply(KeyLocation, devices.AvailAvailable, "", locationState(*l)); err != nil {
			return ReportResult{}, err
		}
		if zone != "" {
			if err := apply(KeyZone, devices.AvailAvailable, "", valueState(ZoneValue(zone, zones))); err != nil {
				return ReportResult{}, err
			}
			if err := applyPresence(apply, zone, zones); err != nil {
				return ReportResult{}, err
			}
		}
		d.ZoneID = zone
		t := l.Timestamp.UTC()
		d.LocationAt = &t
	}
	if b := in.Battery; b != nil {
		if b.Level != nil {
			if err := apply(KeyBattery, devices.AvailAvailable, "", batteryLevelState(*b.Level)); err != nil {
				return ReportResult{}, err
			}
		}
		if b.State != "" {
			if err := apply(KeyBatteryState, devices.AvailAvailable, "", valueState(b.State)); err != nil {
				return ReportResult{}, err
			}
		}
	}
	if err := apply(KeyLastReport, devices.AvailAvailable, "", valueState(now.UTC().Format(time.RFC3339))); err != nil {
		return ReportResult{}, err
	}
	if err := apply(KeyConnectivity, devices.AvailAvailable, "", onState(true)); err != nil {
		return ReportResult{}, err
	}
	delete(s.offline, id)
	var locAt any
	if d.LocationAt != nil {
		locAt = store.FormatTime(*d.LocationAt)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE mobile_devices SET zone_id = ?, location_at = ?, reported_at = ?, os_version = ?, app_version = ? WHERE id = ?`,
		d.ZoneID, locAt, store.FormatTime(now), d.OSVersion, d.AppVersion, id); err != nil {
		return ReportResult{}, err
	}
	return ReportResult{Zones: zones, ReportIntervalS: int(s.ReportInterval(ctx) / time.Second)}, nil
}

// applyPresence sets the presence capability for the zone a device is in:
// present in a zone flagged as home (Zone.Home; the primary zone is one).
func applyPresence(apply func(string, devices.Availability, string, json.RawMessage) error, zone string, zones []Zone) error {
	if !hasHome(zones) {
		// Without a home there is no "at home": say so instead of guessing.
		return apply(KeyPresence, devices.AvailUnavailable, "home location not set", nil)
	}
	return apply(KeyPresence, devices.AvailAvailable, "", onState(inHome(zone, zones)))
}

// inHome: zone is the ID of a zone with Home set (or the old alias
// HomeZoneID while a primary zone exists).
func inHome(zone string, zones []Zone) bool {
	zone = CanonicalZone(zone, zones)
	for _, z := range zones {
		if z.Home && z.ID == zone {
			return true
		}
	}
	return false
}

// ResyncPresence recomputes the zone value, the labels and the presence of
// every device from its stored zone (after zones, their names or their
// home or primary flag changed); positions stay as they are.
func (s *Service) ResyncPresence(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.list(ctx, "")
	if err != nil {
		return err
	}
	zones, err := s.zones(ctx)
	if err != nil {
		return err
	}
	for _, d := range list {
		// Labels follow a renamed or changed primary zone.
		if err := s.syncSpecLocked(ctx, d, zones); err != nil {
			return err
		}
		if d.ZoneID == "" {
			continue
		}
		id := d.ID
		apply := func(key string, avail devices.Availability, reason string, state json.RawMessage) error {
			// A value that is already there is not written again: no event,
			// so no rule fires for a zone that was merely edited.
			errs, err := s.reg.ApplyStatesFromPlugin(ctx, devices.MobileAppPluginID, []devices.PluginStateUpdate{
				{ExternalCapabilityID: extID(id, key), Availability: avail, Reason: reason, Reported: state, At: s.now()}})
			if err != nil {
				return err
			}
			if errors.Is(errs[0], devices.ErrNotFound) {
				return nil
			}
			return errs[0]
		}
		// The zone value: "home" belongs to whichever zone is primary now.
		if err := apply(KeyZone, devices.AvailAvailable, "", valueState(ZoneValue(CanonicalZone(d.ZoneID, zones), zones))); err != nil {
			return err
		}
		if err := applyPresence(apply, d.ZoneID, zones); err != nil {
			return err
		}
	}
	return nil
}

func hasHome(zones []Zone) bool {
	for _, z := range zones {
		if z.Home {
			return true
		}
	}
	return false
}

// Connectivity.

func (s *Service) run(ctx context.Context) {
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
				slog.Error("mobile: connectivity check failed", "err", err)
			}
		}
	}
}

// Sweep marks the devices offline that did not report for three report
// intervals (since their registration if they never did). The other
// capabilities keep their last values: a phone that stopped reporting is
// not "away", only unreachable.
func (s *Service) Sweep(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.list(ctx, "")
	if err != nil {
		return err
	}
	limit := offlineFactor * s.ReportInterval(ctx)
	now := s.now()
	for _, d := range list {
		ref := d.CreatedAt
		if d.ReportedAt != nil {
			ref = *d.ReportedAt
		}
		if now.Sub(ref) <= limit || s.offline[d.ID] {
			continue
		}
		if err := s.reg.ApplyStateFromPlugin(ctx, devices.MobileAppPluginID, extID(d.ID, KeyConnectivity), devices.AvailAvailable, "", onState(false), now); err != nil {
			if errors.Is(err, devices.ErrNotFound) {
				continue // not reported yet or removed meanwhile
			}
			return err
		}
		s.offline[d.ID] = true
	}
	return nil
}
