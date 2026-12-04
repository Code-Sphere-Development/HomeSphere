package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"

	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
	"smarthome/internal/launcher"
	"smarthome/internal/provider"
)

// ManifestFile is the name of the manifest in a plugin directory.
const ManifestFile = "plugin.yaml"

// Origin is where a plugin comes from, decided by the directory its
// manifest was found in (never by the manifest itself).
type Origin string

// Plugin origins (HostConfig.BundledDirs, ManualDirs, MarketDir).
const (
	OriginBundled Origin = "bundled" // shipped with the core (first --plugin-dir)
	OriginManual  Origin = "manual"  // placed by hand (further --plugin-dir values)
	OriginMarket  Origin = "market"  // installed from the marketplace
)

// ProtocolVersion is the plugin protocol version the core speaks.
const ProtocolVersion = 1

// LocalizedText is a text per language ("de", "en", …).
type LocalizedText map[string]string

// In returns the text in lang, falling back to German, English, then any.
func (t LocalizedText) In(lang string) string {
	for _, l := range []string{lang, "de", "en"} {
		if s := t[l]; s != "" {
			return s
		}
	}
	for _, s := range t {
		return s
	}
	return ""
}

// Page is a UI page a plugin contributes: a custom element loaded from
// Script. Min is the level a user needs to see the page and to fetch the
// plugin's UI files (admin, control or view, like Action.Min; default
// admin), checked by the API.
type Page struct {
	ID      string        `yaml:"id"`
	Title   LocalizedText `yaml:"title"`
	Icon    string        `yaml:"icon"`
	Element string        `yaml:"element"`
	Script  string        `yaml:"script"`
	Min     string        `yaml:"min"`
}

// Action is a plugin action callable through Host.Action; Min is the level
// the caller needs (admin, control or view), checked by the API.
//
// view and control are plugin-wide, not device-scoped: they mean the
// caller's highest level on ANY capability the plugin provides
// (devices.Registry.PluginLevel). A user who may control one of the
// plugin's lamps may therefore call every "min: control" action of the
// plugin; the core does not know which devices an action touches. An
// action that affects particular devices must either require admin or
// check the device itself (it receives no caller identity), and must
// never reveal or change devices beyond what its min level justifies for
// every device of the plugin.
type Action struct {
	ID  string `yaml:"id"`
	Min string `yaml:"min"`
}

// Widget is a dashboard widget type a plugin contributes: a custom element
// defined by Script (an ES module of the plugin, bundled into one file:
// only the widget scripts themselves are served to every user). Type is
// namespaced as p-<plugin>-<type> (WidgetType).
type Widget struct {
	Type                  string `yaml:"type"`
	Script                string `yaml:"script"`
	dashboards.WidgetDecl `yaml:",inline"`
}

// AddDevice is the plugin's entry in the central "Gerät hinzufügen" dialog:
// one of its own pages that shows how a device of the plugin is added
// (pairing, connecting a bridge, …). OnlyEnabled hides the entry while the
// plugin is disabled (a developer tool), instead of offering to enable it.
type AddDevice struct {
	Page        string        `yaml:"page"`
	Title       LocalizedText `yaml:"title"`
	Description LocalizedText `yaml:"description"`
	Icon        string        `yaml:"icon"`
	OnlyEnabled bool          `yaml:"only_enabled"`
}

// UI lists what a plugin contributes to the user interface.
type UI struct {
	Pages     []Page     `yaml:"pages"`
	Actions   []Action   `yaml:"actions"`
	Widgets   []Widget   `yaml:"widgets"`
	AddDevice *AddDevice `yaml:"add_device"`
}

// Manifest is a parsed and validated plugin.yaml. Paths are relative to Dir.
type Manifest struct {
	ID           string        `yaml:"id"`
	Name         LocalizedText `yaml:"name"`
	Version      string        `yaml:"version"`
	Protocol     int           `yaml:"protocol"`
	Executable   string        `yaml:"executable"`
	ConfigSchema string        `yaml:"config_schema"`
	Builtin      bool          `yaml:"builtin"`
	UI           UI            `yaml:"ui"`
	Translations string        `yaml:"translations"`
	// Logo is an optional brand logo of the plugin: a path inside the
	// plugin package to an .svg, .png or .webp file of at most MaxLogoBytes.
	// An invalid logo is dropped with a warning (the plugin still loads).
	Logo string `yaml:"logo"`

	// Runtime is how Executable is run: "" starts it directly, "node" runs
	// it as a script with the node binary.
	Runtime string `yaml:"runtime"`
	// Needs lists what the core provides to the plugin: "mqtt" (broker
	// access in Welcome) and "location" (the home's coordinates and time
	// zone in Welcome and LocationChanged; plugins without it never see them).
	Needs []string `yaml:"needs"`
	// Provides lists the kinds of data the plugin supplies to the core's
	// own features: "tasks" (task lists) and "calendar" (calendars). Only
	// plugins that declare a kind get provider requests of it.
	Provides []string `yaml:"provides"`
	// Devices lists host devices the plugin process may use: "serial"
	// (serial adapters, builtin plugins only).
	Devices []string `yaml:"devices"`
	// MQTTTopics are the topic prefixes the plugin's broker account may use
	// (with needs: [mqtt]); the config key base_topic replaces the first.
	MQTTTopics []string `yaml:"mqtt_topics"`

	// Dir is the absolute plugin directory.
	Dir string `yaml:"-"`

	schema     *jsonschema.Schema // compiled ConfigSchema, nil without one
	schemaJSON any                // ConfigSchema as decoded JSON, for secret fields
}

// Action levels (Action.Min).
const (
	MinAdmin   = "admin"
	MinControl = "control"
	MinView    = "view"
)

var (
	pluginIDPattern = launcher.PluginIDPattern // the launcher builds paths from IDs
	itemIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	versionPattern  = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]+)?$`)
	elementPattern  = dashboards.ElementPattern // custom element name
	widgetPattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,40}$`)
)

// ErrInvalidManifest is wrapped by every validation error of LoadManifest.
var ErrInvalidManifest = errors.New("plugins: invalid manifest")

// LoadManifest reads and validates dir/plugin.yaml. Unknown fields, a wrong
// protocol version, paths leaving the plugin directory and missing files
// are errors; a config schema must compile as JSON Schema 2020-12.
func LoadManifest(dir string) (Manifest, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Manifest{}, err
	}
	raw, err := os.ReadFile(filepath.Join(abs, ManifestFile))
	if err != nil {
		return Manifest{}, fmt.Errorf("plugins: read manifest: %w", err)
	}
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("%w: %s: %v", ErrInvalidManifest, abs, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Manifest{}, fmt.Errorf("%w: %s: more than one YAML document", ErrInvalidManifest, abs)
	}
	m.Dir = abs
	if err := m.validate(); err != nil {
		return Manifest{}, fmt.Errorf("%w: %s: %v", ErrInvalidManifest, abs, err)
	}
	return m, nil
}

func (m *Manifest) validate() error {
	if !pluginIDPattern.MatchString(m.ID) {
		return fmt.Errorf("id %q must match %s", m.ID, pluginIDPattern)
	}
	if devices.IsCoreSource(m.ID) {
		return fmt.Errorf("id %q is reserved for the core's own device sources", m.ID)
	}
	if err := checkText("name", m.Name); err != nil {
		return err
	}
	if !versionPattern.MatchString(m.Version) {
		return fmt.Errorf("version %q is not x.y.z", m.Version)
	}
	if m.Protocol != ProtocolVersion {
		return fmt.Errorf("protocol %d not supported (want %d)", m.Protocol, ProtocolVersion)
	}
	if err := m.checkFile("executable", m.Executable, false, true); err != nil {
		return err
	}
	if err := m.validateRuntime(); err != nil {
		return err
	}
	if m.ConfigSchema != "" {
		if err := m.checkFile("config_schema", m.ConfigSchema, false, false); err != nil {
			return err
		}
		if err := m.compileSchema(); err != nil {
			return fmt.Errorf("config_schema: %v", err)
		}
	}
	if m.Translations != "" {
		if err := m.checkFile("translations", m.Translations, true, false); err != nil {
			return err
		}
	}
	m.validateLogo()
	seen := map[string]bool{}
	for i := range m.UI.Pages {
		p := &m.UI.Pages[i]
		what := fmt.Sprintf("ui.pages[%d]", i)
		if p.Min == "" {
			p.Min = MinAdmin
		}
		if !validMin(p.Min) {
			return fmt.Errorf("%s: min %q must be admin, control or view", what, p.Min)
		}
		if !itemIDPattern.MatchString(p.ID) || seen[p.ID] {
			return fmt.Errorf("%s: id %q invalid or duplicate", what, p.ID)
		}
		seen[p.ID] = true
		if err := checkText(what+".title", p.Title); err != nil {
			return err
		}
		if !elementPattern.MatchString(p.Element) {
			return fmt.Errorf("%s: element %q is not a custom element name", what, p.Element)
		}
		if err := m.checkFile(what+".script", p.Script, false, true); err != nil {
			return err
		}
	}
	if err := m.validateWidgets(); err != nil {
		return err
	}
	if err := m.validateAddDevice(); err != nil {
		return err
	}
	seen = map[string]bool{}
	for i, a := range m.UI.Actions {
		if !itemIDPattern.MatchString(a.ID) || seen[a.ID] {
			return fmt.Errorf("ui.actions[%d]: id %q invalid or duplicate", i, a.ID)
		}
		seen[a.ID] = true
		if !validMin(a.Min) {
			return fmt.Errorf("ui.actions[%d]: min %q must be admin, control or view", i, a.Min)
		}
	}
	return nil
}

// MaxLogoBytes is the largest logo file a manifest may name.
const MaxLogoBytes = 256 << 10

// logoTypes are the file extensions allowed for Manifest.Logo.
var logoTypes = map[string]bool{".svg": true, ".png": true, ".webp": true}

// validateLogo clears Logo (and logs a warning) unless it is a local path to
// an existing regular .svg/.png/.webp file of at most MaxLogoBytes. A broken
// logo never keeps a plugin from loading.
func (m *Manifest) validateLogo() {
	if m.Logo == "" {
		return
	}
	if err := m.checkLogo(); err != nil {
		slog.Warn("plugins: ignoring logo", "plugin", m.ID, "logo", m.Logo, "err", err)
		m.Logo = ""
		return
	}
	m.Logo = path.Clean(filepath.ToSlash(m.Logo))
}

func (m *Manifest) checkLogo() error {
	if !filepath.IsLocal(m.Logo) || !validAssetPath(path.Clean(filepath.ToSlash(m.Logo))) {
		return errors.New("must be a relative path inside the plugin directory")
	}
	if !logoTypes[strings.ToLower(path.Ext(m.Logo))] {
		return errors.New("must be an .svg, .png or .webp file")
	}
	m.Logo = path.Clean(filepath.ToSlash(m.Logo))
	f, err := openAsset(*m, m.Logo)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("is not a regular file")
	}
	if fi.Size() > MaxLogoBytes {
		return fmt.Errorf("is larger than %d bytes", MaxLogoBytes)
	}
	return nil
}

// validateAddDevice requires ui.add_device (if given) to name one of the
// plugin's pages and to have a German and an English title and description.
func (m *Manifest) validateAddDevice() error {
	a := m.UI.AddDevice
	if a == nil {
		return nil
	}
	if !slices.ContainsFunc(m.UI.Pages, func(p Page) bool { return p.ID == a.Page }) {
		return fmt.Errorf("ui.add_device: page %q is not one of ui.pages", a.Page)
	}
	if err := checkText("ui.add_device.title", a.Title); err != nil {
		return err
	}
	return checkText("ui.add_device.description", a.Description)
}

// WidgetType is the dashboard widget type of a plugin widget.
func WidgetType(pluginID, widgetType string) string { return "p-" + pluginID + "-" + widgetType }

func (m *Manifest) validateWidgets() error {
	seen := map[string]bool{}
	for i := range m.UI.Widgets {
		w := &m.UI.Widgets[i]
		what := fmt.Sprintf("ui.widgets[%d]", i)
		if !widgetPattern.MatchString(w.Type) || seen[w.Type] {
			return fmt.Errorf("%s: type %q must match %s and be unique", what, w.Type, widgetPattern)
		}
		seen[w.Type] = true
		if err := w.WidgetDecl.Validate(); err != nil {
			return fmt.Errorf("%s: %v", what, err)
		}
		if strings.ToLower(path.Ext(w.Script)) != ".js" {
			return fmt.Errorf("%s: script %q must be a .js file", what, w.Script)
		}
		if err := m.checkFile(what+".script", w.Script, false, true); err != nil {
			return err
		}
	}
	return nil
}

// Values of Manifest.Runtime, Needs and Devices.
const (
	RuntimeNode  = launcher.RuntimeNode
	NeedMQTT     = "mqtt"
	NeedLocation = "location"
	DeviceSerial = launcher.DeviceSerial
)

func (m *Manifest) validateRuntime() error {
	if m.Runtime != "" && m.Runtime != RuntimeNode {
		return fmt.Errorf("runtime %q must be empty or %q", m.Runtime, RuntimeNode)
	}
	for _, n := range m.Needs {
		if n != NeedMQTT && n != NeedLocation {
			return fmt.Errorf("needs %q is not supported (only %q and %q)", n, NeedMQTT, NeedLocation)
		}
	}
	for i, k := range m.Provides {
		if !provider.Valid(k) || slices.Contains(m.Provides[:i], k) {
			return fmt.Errorf("provides %q must be %q or %q, each at most once", k, provider.KindTasks, provider.KindCalendar)
		}
	}
	for _, d := range m.Devices {
		if d != DeviceSerial {
			return fmt.Errorf("devices %q is not supported (only %q)", d, DeviceSerial)
		}
		if !m.Builtin {
			return fmt.Errorf("devices %q is only allowed for builtin plugins", d)
		}
	}
	if len(m.MQTTTopics) > 0 && !m.NeedsContains(NeedMQTT) {
		return fmt.Errorf("mqtt_topics needs needs: [mqtt]")
	}
	for _, t := range m.MQTTTopics {
		if !validTopicPrefix(t) {
			return fmt.Errorf("mqtt_topics %q is not a plain topic prefix", t)
		}
	}
	return nil
}

// validTopicPrefix reports whether t is a plain MQTT topic prefix: not
// empty, no wildcards, no leading $ or /, no trailing /.
func validTopicPrefix(t string) bool {
	return t != "" && !strings.ContainsAny(t, "#+") && !strings.HasPrefix(t, "$") &&
		!strings.HasPrefix(t, "/") && !strings.HasSuffix(t, "/")
}

// topicsOverlap reports whether two topic prefixes share topics: equal,
// or one is a parent level of the other ("a" and "a/b", not "a" and "ab").
func topicsOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// originRank orders the origins by precedence on a topic overlap: bundled
// before manual before market (lower wins).
func originRank(o Origin) int {
	switch o {
	case OriginBundled:
		return 0
	case OriginManual:
		return 1
	}
	return 2
}

// topicConflicts finds the plugins whose mqtt_topics overlap another
// plugin's: the broker isolates plugins by these prefixes, so two plugins
// sharing one could read and write each other's messages. Of an overlap
// between origins only the plugin of the lower origin is affected (bundled
// before manual before market): a market plugin must not take a bundled
// plugin's topics away, whether or not it is enabled. Within one origin
// both are (which one is legitimate cannot be told). Returns an error per
// affected plugin ID.
func topicConflicts(ps []Discovered) map[string]error {
	out := map[string]error{}
	for i, a := range ps {
		for _, b := range ps[i+1:] {
			for _, ta := range a.Manifest.MQTTTopics {
				for _, tb := range b.Manifest.MQTTTopics {
					if !topicsOverlap(ta, tb) {
						continue
					}
					ra, rb := originRank(a.Origin), originRank(b.Origin)
					if out[a.Manifest.ID] == nil && ra >= rb {
						out[a.Manifest.ID] = fmt.Errorf("mqtt_topics %q overlaps %q of plugin %q", ta, tb, b.Manifest.ID)
					}
					if out[b.Manifest.ID] == nil && rb >= ra {
						out[b.Manifest.ID] = fmt.Errorf("mqtt_topics %q overlaps %q of plugin %q", tb, ta, a.Manifest.ID)
					}
				}
			}
		}
	}
	return out
}

// ProvidesKind reports whether the manifest declares provides: [kind].
func (m *Manifest) ProvidesKind(kind string) bool { return slices.Contains(m.Provides, kind) }

// NeedsContains reports whether the manifest lists need in needs.
func (m *Manifest) NeedsContains(need string) bool { return slices.Contains(m.Needs, need) }

func validMin(m string) bool { return m == MinAdmin || m == MinControl || m == MinView }

// checkText requires a German and an English text.
func checkText(what string, t LocalizedText) error {
	if strings.TrimSpace(t["de"]) == "" || strings.TrimSpace(t["en"]) == "" {
		return fmt.Errorf("%s needs de and en", what)
	}
	return nil
}

// checkFile requires rel to be a lexically local path below the plugin
// directory (no "..", not absolute) that exists (symlinks are followed by
// os.Stat) and is a directory if dir, a non-directory otherwise. It does not
// confine symlinks to the plugin directory; ServeAsset does that when files
// are delivered.
func (m *Manifest) checkFile(what, rel string, dir, required bool) error {
	if rel == "" {
		if required {
			return fmt.Errorf("%s is required", what)
		}
		return nil
	}
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("%s %q must be a relative path inside the plugin directory", what, rel)
	}
	fi, err := os.Stat(filepath.Join(m.Dir, rel))
	if err != nil {
		return fmt.Errorf("%s: %v", what, err)
	}
	if fi.IsDir() != dir {
		if dir {
			return fmt.Errorf("%s %q is not a directory", what, rel)
		}
		return fmt.Errorf("%s %q is a directory", what, rel)
	}
	return nil
}

func (m *Manifest) compileSchema() error {
	raw, err := os.ReadFile(filepath.Join(m.Dir, m.ConfigSchema))
	if err != nil {
		return err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(jsonschema.SchemeURLLoader{}) // no external references: nothing loaded from disk or network
	const url = "plugin-config-schema.json"
	if err := c.AddResource(url, doc); err != nil {
		return err
	}
	sch, err := c.Compile(url)
	if err != nil {
		return err
	}
	m.schema = sch
	if err := json.Unmarshal(raw, &m.schemaJSON); err != nil {
		return err
	}
	// Fail closed: a password field secretPaths cannot locate would be stored
	// and returned in plain text.
	if all, found := countPasswordFormats(m.schemaJSON), len(secretPaths(m.schemaJSON)); all != found {
		return fmt.Errorf(`"format": "password" is only supported on fields reached through nested "properties" `+
			"(found %d, reachable %d)", all, found)
	}
	return nil
}

// countPasswordFormats counts every object with "format": "password"
// anywhere in a decoded JSON document.
func countPasswordFormats(v any) int {
	n := 0
	switch t := v.(type) {
	case map[string]any:
		if f, _ := t["format"].(string); f == "password" {
			n++
		}
		for _, sub := range t {
			n += countPasswordFormats(sub)
		}
	case []any:
		for _, sub := range t {
			n += countPasswordFormats(sub)
		}
	}
	return n
}

// action returns the declared action with the given id.
func (m *Manifest) action(id string) (Action, bool) {
	for _, a := range m.UI.Actions {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

// maxTranslationBytes bounds one translation file served to the admin UI.
const maxTranslationBytes = 64 << 10

// TranslationLanguages are the languages the core offers.
var TranslationLanguages = []string{"de", "en"}

// LoadTranslations reads the plugin's translation files (<translations>/<lang>.json,
// a flat object of strings). Missing, oversized or invalid files are left out.
func (m *Manifest) LoadTranslations() map[string]map[string]string {
	out := map[string]map[string]string{}
	if m.Translations == "" {
		return out
	}
	for _, lang := range TranslationLanguages {
		f, err := os.Open(filepath.Join(m.Dir, m.Translations, lang+".json"))
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxTranslationBytes+1))
		f.Close()
		if err != nil || len(raw) > maxTranslationBytes {
			continue
		}
		var msgs map[string]string
		if json.Unmarshal(raw, &msgs) != nil {
			continue
		}
		out[lang] = msgs
	}
	return out
}
