package plugins

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// Settings keys of the plugins package.
const (
	// SettingCommandTimeout is how long the core waits for the answer to a
	// command, action or snapshot request (a duration).
	SettingCommandTimeout = "plugin_command_timeout"
	// SettingStartTimeout is how long a started plugin has to report Ready
	// before it is restarted (a duration).
	SettingStartTimeout = "plugin_start_timeout"
	// SettingLocale is the language sent to plugins in Welcome.
	SettingLocale = "plugin_locale"
)

const (
	defaultCommandTimeout = 10 * time.Second
	defaultStartTimeout   = 30 * time.Second
	defaultLocale         = "de"
)

// RegisterSettings declares the settings of the plugins package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingCommandTimeout, defaultCommandTimeout, settings.MinDuration(time.Second))
	s.Register(SettingStartTimeout, defaultStartTimeout, settings.MinDuration(time.Second))
	s.Register(SettingLocale, defaultLocale, func(v any) error {
		if l, _ := v.(string); l != "de" && l != "en" {
			return errors.New("must be de or en")
		}
		return nil
	})
}

// Masked replaces secret values in GetConfig; passed to SetConfig it keeps
// the stored secret.
const Masked = "********"

// Errors of the configuration API.
var (
	ErrNotFound      = errors.New("plugins: not found")
	ErrDisabled      = errors.New("plugins: disabled")
	ErrInvalidConfig = errors.New("plugins: invalid config")
)

func (h *Host) duration(ctx context.Context, key string, def time.Duration) time.Duration {
	if h.cfg.Settings == nil {
		return def
	}
	d, err := h.cfg.Settings.GetDuration(ctx, key)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

func (h *Host) locale(ctx context.Context) string {
	l, err := h.readLocale(ctx)
	if err != nil {
		return defaultLocale
	}
	return l
}

// readLocale is the system language; the default if none is stored, an error
// if the setting cannot be read.
func (h *Host) readLocale(ctx context.Context) (string, error) {
	if h.cfg.Settings == nil {
		return defaultLocale, nil
	}
	l, err := h.cfg.Settings.GetString(ctx, SettingLocale)
	if err != nil {
		return "", err
	}
	if l == "" {
		return defaultLocale, nil
	}
	return l, nil
}

// ensureRow creates the plugins row on first discovery; builtin plugins
// start enabled. It returns whether the plugin is enabled.
func (h *Host) ensureRow(ctx context.Context, m Manifest) (bool, error) {
	if _, err := h.cfg.DB.ExecContext(ctx, `INSERT OR IGNORE INTO plugins (id, enabled, status, updated_at) VALUES (?, ?, ?, ?)`,
		m.ID, b2i(m.Builtin), StatusStopped, store.FormatTime(h.now())); err != nil {
		return false, err
	}
	var enabled bool
	err := h.cfg.DB.QueryRowContext(ctx, `SELECT enabled FROM plugins WHERE id = ?`, m.ID).Scan(&enabled)
	return enabled, err
}

// StoreDisabled records plugin id as disabled in the plugins table,
// creating its row if missing and keeping a stored configuration: a market
// plugin starts disabled after its first install and after a removal that
// kept its data. Host.Rescan applies it.
func StoreDisabled(ctx context.Context, db *store.DB, id string, now time.Time) error {
	_, err := db.ExecContext(ctx, `INSERT INTO plugins (id, enabled, status, updated_at) VALUES (?, 0, ?, ?)
		ON CONFLICT (id) DO UPDATE SET enabled = 0, updated_at = excluded.updated_at`,
		id, StatusStopped, store.FormatTime(now))
	return err
}

// DeleteStored removes the plugins row of id, configuration included
// (removal of a market plugin with its data).
func DeleteStored(ctx context.Context, db *store.DB, id string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM plugins WHERE id = ?`, id)
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// jsonPath is the location of a field in a configuration object: the keys
// of the nested objects leading to it.
type jsonPath []string

// pointer encodes p as a JSON pointer (RFC 6901), the key in secret_fields.
func (p jsonPath) pointer() string {
	var b strings.Builder
	r := strings.NewReplacer("~", "~0", "/", "~1")
	for _, k := range p {
		b.WriteByte('/')
		b.WriteString(r.Replace(k))
	}
	return b.String()
}

// secretPaths returns the fields of a schema with "format": "password",
// following "properties" of nested objects (not $ref, arrays or
// combinators), in a stable order. LoadManifest rejects schemas with
// password fields elsewhere (countPasswordFormats), so none is missed.
func secretPaths(schema any) []jsonPath {
	var out []jsonPath
	var walk func(s any, prefix jsonPath)
	walk = func(s any, prefix jsonPath) {
		obj, ok := s.(map[string]any)
		if !ok {
			return
		}
		props, ok := obj["properties"].(map[string]any)
		if !ok {
			return
		}
		for _, name := range slices.Sorted(maps.Keys(props)) {
			path := append(append(jsonPath{}, prefix...), name)
			sub, _ := props[name].(map[string]any)
			if f, _ := sub["format"].(string); f == "password" {
				out = append(out, path)
				continue
			}
			walk(sub, path)
		}
	}
	walk(schema, nil)
	return out
}

func getPath(obj map[string]any, p jsonPath) (any, bool) {
	cur := obj
	for i, k := range p {
		v, ok := cur[k]
		if !ok {
			return nil, false
		}
		if i == len(p)-1 {
			return v, true
		}
		if cur, ok = v.(map[string]any); !ok {
			return nil, false
		}
	}
	return nil, false
}

// setPath sets the field at p, creating missing intermediate objects.
func setPath(obj map[string]any, p jsonPath, v any) {
	cur := obj
	for _, k := range p[:len(p)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[k] = next
		}
		cur = next
	}
	cur[p[len(p)-1]] = v
}

func deletePath(obj map[string]any, p jsonPath) {
	cur := obj
	for _, k := range p[:len(p)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
	delete(cur, p[len(p)-1])
}

// decodeObject decodes a JSON object keeping numbers exact.
func decodeObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("trailing data")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("not a JSON object")
	}
	return obj, nil
}

// storedConfig is a plugins row's configuration: the public part and the
// sealed secrets by JSON pointer.
type storedConfig struct {
	public  map[string]any
	secrets map[string]string
}

func loadConfig(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) (storedConfig, error) {
	var pub, sec string
	err := q.QueryRowContext(ctx, `SELECT config_json, secret_fields FROM plugins WHERE id = ?`, id).Scan(&pub, &sec)
	if errors.Is(err, sql.ErrNoRows) {
		return storedConfig{}, ErrNotFound
	}
	if err != nil {
		return storedConfig{}, err
	}
	c := storedConfig{secrets: map[string]string{}}
	if c.public, err = decodeObject([]byte(pub)); err != nil {
		return storedConfig{}, fmt.Errorf("plugins: stored config of %s: %w", id, err)
	}
	if err := json.Unmarshal([]byte(sec), &c.secrets); err != nil {
		return storedConfig{}, fmt.Errorf("plugins: stored secrets of %s: %w", id, err)
	}
	return c, nil
}

func (h *Host) openSecret(sealed string) (any, error) { return openSealed(h.box, sealed) }

// openSealed opens a sealed secret field value (JSON).
func openSealed(box *secrets.Box, sealed string) (any, error) {
	plain, err := box.Open(sealed)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.UseNumber()
	var v any
	return v, dec.Decode(&v)
}

// prepareConfig validates the configuration obj of plugin man against its
// schema and splits it into the public part (config_json) and the sealed
// secret fields (secret_fields), given the stored configuration old. It
// returns them with the full configuration as sent to the plugin.
//
// A secret field given as Masked keeps the stored secret. keepMissing
// (configuration import) also keeps it for a field that is null or
// absent; a secret that is then not stored either is missing: it is
// validated as present (Masked in its place) and must be entered after the
// import. Without keepMissing an absent secret field is removed and any
// other value is sealed.
func prepareConfig(man *Manifest, box *secrets.Box, old storedConfig, obj map[string]any, keepMissing bool) (pub, sec string, full map[string]any, err error) {
	paths := secretPaths(man.schemaJSON)
	sealedOut := map[string]string{}
	var fresh, missing []jsonPath
	for _, path := range paths {
		v, ok := getPath(obj, path)
		keep := keepMissing && (!ok || v == nil)
		if s, isStr := v.(string); ok && isStr && s == Masked {
			keep = true
		}
		if !ok && !keep {
			continue
		}
		ptr := path.pointer()
		if !keep {
			fresh = append(fresh, path)
			continue
		}
		sealed, had := old.secrets[ptr]
		if !had {
			deletePath(obj, path)
			if keepMissing {
				missing = append(missing, path)
			}
			continue
		}
		plain, err := openSealed(box, sealed)
		if err != nil {
			return "", "", nil, fmt.Errorf("plugins: open secret %s of %s: %w", ptr, man.ID, err)
		}
		setPath(obj, path, plain)
		sealedOut[ptr] = sealed
	}
	if man.schema != nil {
		check := obj
		if len(missing) > 0 {
			if check, err = deepCopy(obj); err != nil {
				return "", "", nil, err
			}
			for _, path := range missing {
				setPath(check, path, Masked)
			}
		}
		if err := man.schema.Validate(any(check)); err != nil {
			return "", "", nil, fmt.Errorf("%w: %s", ErrInvalidConfig, validationMessage(err, paths))
		}
	}
	if full, err = deepCopy(obj); err != nil {
		return "", "", nil, err
	}
	for _, path := range fresh {
		v, _ := getPath(obj, path)
		b, err := json.Marshal(v)
		if err != nil {
			return "", "", nil, err
		}
		if sealedOut[path.pointer()], err = box.Seal(b); err != nil {
			return "", "", nil, err
		}
	}
	for _, path := range paths {
		deletePath(obj, path)
	}
	pubRaw, err := json.Marshal(obj)
	if err != nil {
		return "", "", nil, err
	}
	secRaw, err := json.Marshal(sealedOut)
	if err != nil {
		return "", "", nil, err
	}
	return string(pubRaw), string(secRaw), full, nil
}

// SetConfig validates cfg against the plugin's config schema (any JSON
// object without one) and stores it. Fields with "format": "password" are
// sealed with secrets.Box; the value Masked keeps the stored secret. A
// connected plugin receives ConfigChanged.
func (h *Host) SetConfig(ctx context.Context, id string, cfg json.RawMessage) error {
	p := h.plugin(id)
	if p == nil {
		return ErrNotFound
	}
	obj, err := decodeObject(cfg)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	var full map[string]any
	err = h.cfg.DB.Tx(ctx, func(tx *sql.Tx) error {
		old, err := loadConfig(ctx, tx, id)
		if err != nil {
			return err
		}
		var pub, sec string
		if pub, sec, full, err = prepareConfig(&p.man, h.box, old, obj, false); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE plugins SET config_json = ?, secret_fields = ?, updated_at = ? WHERE id = ?`,
			pub, sec, store.FormatTime(h.now()), id)
		return err
	})
	if err != nil {
		return err
	}
	b, err := json.Marshal(full)
	if err != nil {
		return err
	}
	h.notifyConfig(ctx, p, string(b))
	return nil
}

// ConfigCodec validates and seals plugin configurations for the
// configuration import and tells the export which fields are secret,
// from the plugins' manifests – without running them (the offline
// commands; the running core uses the Host, which offers the same).
type ConfigCodec struct {
	mans map[string]*Manifest
	box  *secrets.Box
}

// NewConfigCodec returns a codec for the manifests (Discover).
func NewConfigCodec(mans []Manifest, box *secrets.Box) *ConfigCodec {
	c := &ConfigCodec{mans: map[string]*Manifest{}, box: box}
	for i := range mans {
		c.mans[mans[i].ID] = &mans[i]
	}
	return c
}

// SecretPointers returns the JSON pointers of the secret fields of plugin
// id; false if the plugin is not installed.
func (c *ConfigCodec) SecretPointers(id string) ([]string, bool) {
	m, ok := c.mans[id]
	if !ok {
		return nil, false
	}
	return secretPointers(m), true
}

// PrepareImportTx validates the imported configuration cfg of plugin id
// against its manifest's schema and returns config_json and secret_fields
// to store: secret fields that are null, absent or Masked keep the stored
// sealed value (a secret neither given nor stored must be entered after
// the import), other values are sealed. ErrNotFound if the plugin is not
// installed, ErrInvalidConfig if the configuration does not match.
func (c *ConfigCodec) PrepareImportTx(ctx context.Context, tx *sql.Tx, id string, cfg map[string]any) (string, string, error) {
	m, ok := c.mans[id]
	if !ok {
		return "", "", ErrNotFound
	}
	return prepareImport(ctx, tx, m, c.box, id, cfg)
}

// SecretPointers is ConfigCodec.SecretPointers for the discovered plugins.
func (h *Host) SecretPointers(id string) ([]string, bool) {
	p := h.plugin(id)
	if p == nil {
		return nil, false
	}
	return secretPointers(&p.man), true
}

// PrepareImportTx is ConfigCodec.PrepareImportTx for the discovered
// plugins. After committing, ReloadStored applies the configuration.
func (h *Host) PrepareImportTx(ctx context.Context, tx *sql.Tx, id string, cfg map[string]any) (string, string, error) {
	p := h.plugin(id)
	if p == nil {
		return "", "", ErrNotFound
	}
	return prepareImport(ctx, tx, &p.man, h.box, id, cfg)
}

func secretPointers(m *Manifest) []string {
	paths := secretPaths(m.schemaJSON)
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = p.pointer()
	}
	return out
}

func prepareImport(ctx context.Context, tx *sql.Tx, m *Manifest, box *secrets.Box, id string, cfg map[string]any) (string, string, error) {
	old, err := loadConfig(ctx, tx, id)
	if errors.Is(err, ErrNotFound) {
		old, err = storedConfig{public: map[string]any{}, secrets: map[string]string{}}, nil
	}
	if err != nil {
		return "", "", err
	}
	obj, err := deepCopy(cfg)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	pub, sec, _, err := prepareConfig(m, box, old, obj, true)
	return pub, sec, err
}

func deepCopy(obj map[string]any) (map[string]any, error) {
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return decodeObject(b)
}

// GetConfig returns the stored configuration with every stored secret
// replaced by Masked.
func (h *Host) GetConfig(ctx context.Context, id string) (json.RawMessage, error) {
	if h.plugin(id) == nil {
		return nil, ErrNotFound
	}
	c, err := loadConfig(ctx, h.cfg.DB, id)
	if err != nil {
		return nil, err
	}
	for ptr := range c.secrets {
		setPath(c.public, parsePointer(ptr), Masked)
	}
	b, err := json.Marshal(c.public)
	return b, err
}

// ConfigSchema returns the plugin's configuration schema (JSON) and its
// translations ({"de": {key: text}, ...}) for the administration form;
// a nil schema if the plugin has none. ErrNotFound if unknown.
func (h *Host) ConfigSchema(id string) (json.RawMessage, map[string]map[string]string, error) {
	p := h.plugin(id)
	if p == nil {
		return nil, nil, ErrNotFound
	}
	if p.man.schemaJSON == nil {
		return nil, nil, nil
	}
	schema, err := json.Marshal(p.man.schemaJSON)
	if err != nil {
		return nil, nil, err
	}
	return schema, p.man.LoadTranslations(), nil
}

// pluginConfig returns the configuration with secrets in plain text, as
// sent to the plugin.
func (h *Host) pluginConfig(ctx context.Context, id string) (json.RawMessage, error) {
	c, err := loadConfig(ctx, h.cfg.DB, id)
	if err != nil {
		return nil, err
	}
	for ptr, sealed := range c.secrets {
		v, err := h.openSecret(sealed)
		if err != nil {
			return nil, fmt.Errorf("plugins: open secret %s of %s: %w", ptr, id, err)
		}
		setPath(c.public, parsePointer(ptr), v)
	}
	return json.Marshal(c.public)
}

// parsePointer decodes a JSON pointer written by jsonPath.pointer.
func parsePointer(ptr string) jsonPath {
	parts := strings.Split(strings.TrimPrefix(ptr, "/"), "/")
	r := strings.NewReplacer("~1", "/", "~0", "~")
	for i, p := range parts {
		parts[i] = r.Replace(p)
	}
	return parts
}

// validationMessage describes a schema violation without echoing values of
// secret fields (some keywords quote the offending value).
func validationMessage(err error, secretPaths []jsonPath) string {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return err.Error()
	}
	secret := func(loc string) bool {
		for _, p := range secretPaths {
			ptr := p.pointer()
			if loc == ptr || strings.HasPrefix(loc, ptr+"/") {
				return true
			}
		}
		return false
	}
	var msgs []string
	var walk func(u jsonschema.OutputUnit)
	walk = func(u jsonschema.OutputUnit) {
		if len(u.Errors) == 0 && u.Error != nil {
			loc := u.InstanceLocation
			if loc == "" {
				loc = "/"
			}
			if secret(u.InstanceLocation) {
				msgs = append(msgs, loc+": invalid value")
			} else {
				msgs = append(msgs, loc+": "+u.Error.String())
			}
		}
		for _, sub := range u.Errors {
			walk(sub)
		}
	}
	walk(*ve.BasicOutput())
	slices.Sort(msgs)
	msgs = slices.Compact(msgs)
	if len(msgs) == 0 {
		return "does not match the config schema"
	}
	return strings.Join(msgs, "; ")
}
