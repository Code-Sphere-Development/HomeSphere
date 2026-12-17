package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/market"
	"smarthome/internal/plugingh"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// sandboxCSP is set on plugin files that are not scripts (Ruling 22) and on
// camera snapshots: opened directly, they cannot run script in the core's
// origin, and they are never framed (noFraming).
const sandboxCSP = "sandbox; default-src 'none'; " + noFraming

// maxActionPayload bounds the payload of a plugin action.
const maxActionPayload = 64 << 10

// pluginRights says what the actor may do with one plugin: admin (signed-in
// administrators, never tokens) may do everything, otherwise the highest
// level the actor has on a capability of the plugin decides.
type pluginRights struct {
	admin bool
	level policy.Level
}

func (p pluginRights) allows(min string) bool {
	switch min {
	case plugins.MinView:
		return p.admin || p.level >= policy.LevelView
	case plugins.MinControl:
		return p.admin || p.level >= policy.LevelControl
	default: // admin, also anything unknown
		return p.admin
	}
}

// pluginFor returns plugin id and the request's rights on it; on failure
// (unknown plugin: 404) it has written the response.
func (s *server) pluginFor(w http.ResponseWriter, r *http.Request, id string) (plugins.PluginStatus, pluginRights, bool) {
	p, found := s.pluginStatus(r.Context(), id)
	if !found {
		notFound(w, r)
		return plugins.PluginStatus{}, pluginRights{}, false
	}
	rights, err := s.pluginRightsOf(r, id)
	if err != nil {
		internalError(w, r, err)
		return plugins.PluginStatus{}, pluginRights{}, false
	}
	return p, rights, true
}

// pluginStatus returns plugin id as the host lists it.
func (s *server) pluginStatus(ctx context.Context, id string) (plugins.PluginStatus, bool) {
	for _, p := range s.deps.Plugins.List(ctx) {
		if p.ID == id {
			return p, true
		}
	}
	return plugins.PluginStatus{}, false
}

// pluginRightsOf returns the request's rights on plugin id.
func (s *server) pluginRightsOf(r *http.Request, id string) (pluginRights, error) {
	ctx := r.Context()
	a := authFrom(ctx)
	// Plugin actions are not split into reading and changing ones, so a
	// read-only token is never the plugin's administrator.
	rights := pluginRights{admin: a.canAdminister()}
	if !rights.admin {
		lv, err := s.deps.Devices.PluginLevel(ctx, a.actor, id)
		if err != nil {
			return pluginRights{}, err
		}
		rights.level = lv
	}
	return rights, nil
}

type pluginPageView struct {
	ID        string                `json:"id"`
	Title     plugins.LocalizedText `json:"title"`
	Icon      string                `json:"icon"`
	Element   string                `json:"element"`
	ScriptURL string                `json:"script_url"`
}

type pluginActionView struct {
	ID  string `json:"id"`
	Min string `json:"min"`
}

func assetURL(pluginID, file string) string {
	return pluginAssetPrefix + pluginID + "/assets/" + path.Clean(file)
}

// logoURL is where the logo of a plugin is served, "" without a logo.
func logoURL(man plugins.Manifest) string {
	if man.Logo == "" {
		return ""
	}
	return pluginAssetPrefix + man.ID + "/logo"
}

// logoCSP keeps a logo (an SVG may carry script) inert even when opened
// directly: no script, no network, sandboxed, never framed.
const logoCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox; " + noFraming

// pluginLogo serves the logo of a plugin to administrators and to users the
// plugin offers something (as GET /plugins lists it); everything else is a 404.
func (s *server) pluginLogo(w http.ResponseWriter, r *http.Request) {
	p, rights, ok := s.pluginFor(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	if p.Manifest.Logo == "" || (!rights.admin && viewPluginUI(p.Manifest, p.Origin, rights).empty()) {
		notFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", logoCSP)
	s.deps.Plugins.ServeAsset(w, r, p.ID, p.Manifest.Logo)
}

// pluginUIView is what a plugin offers one user: its pages and actions the
// user may use, in manifest order.
type pluginUIView struct {
	PluginID string                `json:"plugin_id"`
	Name     plugins.LocalizedText `json:"name"`
	Pages    []pluginPageView      `json:"pages"`
	Actions  []pluginActionView    `json:"actions"`
	// Widgets are the plugin's dashboard widget types (p-<plugin>-<type>,
	// see GET /widgets); they do not make a plugin listed on their own.
	Widgets []string `json:"widgets"`
	// Sandboxed: the plugin's pages run in the sandbox frame (a market
	// plugin, spec 10.1).
	Sandboxed bool `json:"sandboxed"`
	// TranslationsURL is where the plugin's translation files lie
	// (<url>/<lang>.json, served with its UI assets); "" = none.
	TranslationsURL string `json:"translations_url,omitempty"`
	// AddDevicePage is the page the "Gerät hinzufügen" dialog opens
	// (ui.add_device); "" = none. Next to other pages it is not listed.
	AddDevicePage string `json:"add_device_page,omitempty"`
	// LogoURL is the plugin's brand logo (GET /plugins/{id}/logo); "" = none.
	LogoURL string `json:"logo_url,omitempty"`
}

func (v pluginUIView) empty() bool { return len(v.Pages) == 0 && len(v.Actions) == 0 }

// pluginSandboxed reports whether the UI of a plugin of origin o runs in
// the sandbox frame: market plugins do, bundled and hand-placed ones run
// in the platform's origin (spec 10.1).
func pluginSandboxed(o plugins.Origin) bool { return o == plugins.OriginMarket }

func viewPluginUI(man plugins.Manifest, origin plugins.Origin, rights pluginRights) pluginUIView {
	out := pluginUIView{PluginID: man.ID, Name: man.Name, Pages: []pluginPageView{}, Actions: []pluginActionView{},
		Widgets: []string{}, Sandboxed: pluginSandboxed(origin)}
	if man.Translations != "" {
		out.TranslationsURL = assetURL(man.ID, man.Translations)
	}
	out.LogoURL = logoURL(man)
	if man.UI.AddDevice != nil {
		out.AddDevicePage = man.UI.AddDevice.Page
	}
	for _, w := range man.UI.Widgets {
		out.Widgets = append(out.Widgets, plugins.WidgetType(man.ID, w.Type))
	}
	for _, p := range man.UI.Pages {
		if rights.allows(p.Min) {
			out.Pages = append(out.Pages, pluginPageView{ID: p.ID, Title: p.Title, Icon: p.Icon, Element: p.Element,
				ScriptURL: assetURL(man.ID, p.Script)})
		}
	}
	for _, a := range man.UI.Actions {
		if rights.allows(a.Min) {
			out.Actions = append(out.Actions, pluginActionView{ID: a.ID, Min: a.Min})
		}
	}
	return out
}

// manifestUI lists the pages and actions of a plugin the user may use, in
// manifest order. A plugin offering the user nothing is a 404.
func (s *server) manifestUI(w http.ResponseWriter, r *http.Request) {
	p, rights, ok := s.pluginFor(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	out := viewPluginUI(p.Manifest, p.Origin, rights)
	if out.empty() {
		notFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// listPluginUIs answers, for every plugin offering the user something, what
// manifestUI would answer, in the host's order (name, then ID). Plugins
// offering nothing are left out, so it reveals no more than manifestUI.
func (s *server) listPluginUIs(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Plugins []pluginUIView `json:"plugins"`
	}{Plugins: []pluginUIView{}}
	ctx := plugins.WithLanguage(r.Context(), authFrom(r.Context()).user.Locale)
	for _, p := range s.deps.Plugins.List(ctx) {
		rights, err := s.pluginRightsOf(r, p.ID)
		if err != nil {
			internalError(w, r, err)
			return
		}
		if v := viewPluginUI(p.Manifest, p.Origin, rights); !v.empty() {
			out.Plugins = append(out.Plugins, v)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// pluginAction runs a plugin action after checking its min level. Every
// call is audited (without the payload, which may hold anything).
func (s *server) pluginAction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, rights, ok := s.pluginFor(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	man := p.Manifest
	name := chi.URLParam(r, "action")
	if s.oauthRedirectURIAction(w, r, p, rights, name) {
		return
	}
	var action *plugins.Action
	for i := range man.UI.Actions {
		if man.UI.Actions[i].ID == name {
			action = &man.UI.Actions[i]
		}
	}
	if action == nil {
		notFound(w, r)
		return
	}
	if !rights.allows(action.Min) {
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient rights for this action")
		return
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxActionPayload))
	if err != nil {
		invalidInput(w, "payload too large")
		return
	}
	if len(payload) > 0 && !json.Valid(payload) {
		invalidInput(w, "payload must be JSON")
		return
	}
	res, err := s.deps.Plugins.Action(ctx, man.ID, name, payload)
	a := authFrom(ctx)
	result := audit.ResultOK
	if err != nil {
		result = "error"
	}
	change := map[string]any{"action": name}
	if err != nil {
		// What went wrong, for the audit log: the plugin's error code (no
		// message: it may carry anything the plugin put there), or the kind
		// of failure on the core's side.
		change["error"] = actionErrorCode(err)
	}
	e := audit.AdminEntry(a.auditActor(), "plugin.action", "plugin", man.ID, man.Name.In("en"), change)
	e.Result, e.SecurityRelevant = result, action.Min == plugins.MinAdmin
	s.record(ctx, e)
	switch {
	case errors.Is(err, plugins.ErrNotFound), errors.Is(err, plugins.ErrUnknownAction):
		notFound(w, r)
		return
	case errors.Is(err, plugins.ErrInvalidPayload):
		invalidInput(w, "payload must be JSON")
		return
	case err != nil:
		if !s.pluginError(w, r, err) {
			internalError(w, r, err)
		}
		return
	}
	if len(res) == 0 {
		res = json.RawMessage("null")
	}
	writeJSON(w, http.StatusOK, map[string]json.RawMessage{"result": res})
}

// actionErrorCode names a failed plugin action for the audit log: the
// plugin's own code as "plugin_<code>" (like the API's error codes), so a
// plugin cannot pass itself off as a failure of the core; unprefixed values
// are the core's kinds of failure.
func actionErrorCode(err error) string {
	var pe *plugins.PluginError
	switch {
	case errors.As(err, &pe):
		if pluginCodeRe.MatchString(pe.Code) && pe.Code != "error" {
			return "plugin_" + pe.Code
		}
		return CodePluginError
	case errors.Is(err, plugins.ErrTimeout):
		return "timeout"
	case errors.Is(err, devices.ErrUnavailable):
		return "unavailable"
	case errors.Is(err, plugins.ErrInvalidReply):
		return "invalid_reply"
	case errors.Is(err, plugins.ErrInvalidPayload):
		return "invalid_payload"
	case errors.Is(err, plugins.ErrUnknownAction), errors.Is(err, plugins.ErrNotFound):
		return "not_found"
	}
	return "internal"
}

// pluginAsset serves a plugin UI file (see servePluginAsset).
func (s *server) pluginAsset(w http.ResponseWriter, r *http.Request) {
	p, rights, ok := s.pluginFor(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	s.servePluginAsset(w, r, p, rights, chi.URLParam(r, "*"), "")
}

// servePluginAsset serves a UI file of plugin p to users who may see at
// least one of its pages (rights), and the widget scripts of an enabled
// plugin to everyone (a widget may sit on any dashboard); everything else
// is a 404. Files that are not scripts are sandboxed; scripts get
// scriptCSP ("" keeps the response's CSP).
func (s *server) servePluginAsset(w http.ResponseWriter, r *http.Request, p plugins.PluginStatus, rights pluginRights, file, scriptCSP string) {
	visible := plugins.IsWidgetScript(p.Manifest, file) && p.Enabled
	for _, pg := range p.Manifest.UI.Pages {
		visible = visible || rights.allows(pg.Min)
	}
	if !visible {
		notFound(w, r)
		return
	}
	if strings.ToLower(path.Ext(file)) != ".js" {
		w.Header().Set("Content-Security-Policy", sandboxCSP)
	} else if scriptCSP != "" {
		w.Header().Set("Content-Security-Policy", scriptCSP)
	}
	s.deps.Plugins.ServeAsset(w, r, p.ID, file)
}

// Handlers: plugin administration.

type adminPluginView struct {
	ID      string                `json:"id"`
	Name    plugins.LocalizedText `json:"name"`
	Version string                `json:"version"`
	Builtin bool                  `json:"builtin"`
	Origin  plugins.Origin        `json:"origin"`
	// MarketSource is the source a market plugin was installed from.
	MarketSource string `json:"market_source"`
	// GitHub is the repository record of a plugin installed from GitHub
	// (Origin "github"); Status "missing": the files are gone (after a
	// restore), Update fetches them again.
	GitHub      *pluginGithubView  `json:"github,omitempty"`
	Enabled     bool               `json:"enabled"`
	Status      string             `json:"status"`
	LastError   string             `json:"last_error"`
	Restarts24h int                `json:"restarts_24h"`
	UpdatedAt   *time.Time         `json:"updated_at"`
	HasConfig   bool               `json:"has_config"`
	LogoURL     string             `json:"logo_url,omitempty"`
	Pages       []adminPageView    `json:"pages"`
	Actions     []pluginActionView `json:"actions"`
}

// originGitHub is the origin of a plugin installed from GitHub (the host
// knows it as a market plugin: its files are in the market directory).
const originGitHub = "github"

// statusMissing is the status of a GitHub plugin whose files are gone.
const statusMissing = "missing"

type adminPageView struct {
	ID    string                `json:"id"`
	Title plugins.LocalizedText `json:"title"`
	Min   string                `json:"min"`
}

func (s *server) adminListPlugins(w http.ResponseWriter, r *http.Request) {
	ctx := plugins.WithLanguage(r.Context(), authFrom(r.Context()).user.Locale)
	list := s.deps.Plugins.List(ctx) // name in the user's language, then ID
	origins, err := s.marketOrigins(ctx, market.TypePlugin)
	if err != nil {
		internalError(w, r, err)
		return
	}
	gh := map[string]plugingh.Record{}
	if s.deps.PluginGitHub != nil {
		recs, err := s.deps.PluginGitHub.List(ctx)
		if err != nil {
			internalError(w, r, err)
			return
		}
		for _, rec := range recs {
			gh[rec.PluginID] = rec
		}
	}
	out := struct {
		Plugins []adminPluginView `json:"plugins"`
	}{Plugins: make([]adminPluginView, 0, len(list))}
	for _, p := range list {
		v := adminPluginView{ID: p.ID, Name: p.Name, Version: p.Version, Builtin: p.Builtin, Origin: p.Origin,
			MarketSource: pluginMarketSource(origins, p), Enabled: p.Enabled, Status: p.Status, LastError: p.LastError, Restarts24h: p.Restarts24h, HasConfig: p.Manifest.ConfigSchema != "" && s.pluginHasSettings(p.ID), LogoURL: logoURL(p.Manifest),
			Pages: []adminPageView{}, Actions: []pluginActionView{}}
		if rec, ok := gh[p.ID]; ok && p.Origin == plugins.OriginMarket {
			v.Origin, v.MarketSource, v.GitHub = originGitHub, "", newPluginGithubView(rec)
			delete(gh, p.ID)
		}
		if !p.UpdatedAt.IsZero() {
			t := p.UpdatedAt
			v.UpdatedAt = &t
		}
		for _, pg := range p.Manifest.UI.Pages {
			v.Pages = append(v.Pages, adminPageView{ID: pg.ID, Title: pg.Title, Min: pg.Min})
		}
		for _, a := range p.Manifest.UI.Actions {
			v.Actions = append(v.Actions, pluginActionView{ID: a.ID, Min: a.Min})
		}
		out.Plugins = append(out.Plugins, v)
	}
	// Records without a plugin: the files are gone; shown so that Update
	// (or Remove) can be used.
	missing := make([]plugingh.Record, 0, len(gh))
	for _, rec := range gh {
		missing = append(missing, rec)
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i].PluginID < missing[j].PluginID })
	for _, rec := range missing {
		out.Plugins = append(out.Plugins, adminPluginView{ID: rec.PluginID, Name: plugins.LocalizedText{"en": rec.PluginID},
			Version: rec.Version, Origin: originGitHub, Status: statusMissing, GitHub: newPluginGithubView(rec),
			Pages: []adminPageView{}, Actions: []pluginActionView{}})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) setPluginEnabled(w http.ResponseWriter, r *http.Request, enabled bool) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	var err error
	action := "plugin.enable"
	if enabled {
		err = s.deps.Plugins.Enable(ctx, id)
	} else {
		action = "plugin.disable"
		err = s.deps.Plugins.Disable(ctx, id)
	}
	if errors.Is(err, plugins.ErrNotFound) {
		notFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, action, "plugin", id, "", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminEnablePlugin(w http.ResponseWriter, r *http.Request) {
	s.setPluginEnabled(w, r, true)
}

func (s *server) adminDisablePlugin(w http.ResponseWriter, r *http.Request) {
	s.setPluginEnabled(w, r, false)
}

// adminRestartPlugin restarts a running plugin (409: it is disabled). The
// answer is 202 with the plugin's status: it is being started, not yet ready.
func (s *server) adminRestartPlugin(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	err := s.deps.Plugins.Restart(r.Context(), id)
	if errors.Is(err, plugins.ErrNotFound) {
		notFound(w, r)
		return
	}
	if errors.Is(err, plugins.ErrDisabled) {
		writeError(w, http.StatusConflict, CodeConflict, "the plugin is disabled")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "plugin.restart", "plugin", id, "", nil)
	status := ""
	for _, p := range s.deps.Plugins.List(r.Context()) {
		if p.ID == id {
			status = p.Status
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"id": id, "status": status})
}

// adminGetPluginConfig returns the configuration with secret fields masked.
func (s *server) adminGetPluginConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.deps.Plugins.GetConfig(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, plugins.ErrNotFound) {
		notFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// adminGetPluginConfigSchema serves the plugin's JSON Schema for the
// configuration form (404: unknown plugin or no configuration).
// pluginHasSettings reports whether the plugin's configuration schema has
// at least one field: an empty schema (properties: {}) offers nothing to set,
// so the plugin list shows no settings button for it.
func (s *server) pluginHasSettings(id string) bool {
	schema, _, err := s.deps.Plugins.ConfigSchema(id)
	if err != nil || len(schema) == 0 {
		return false
	}
	return schemaHasFields(schema)
}

func schemaHasFields(schema []byte) bool {
	var v struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	return json.Unmarshal(schema, &v) == nil && len(v.Properties) > 0
}

func (s *server) adminGetPluginConfigSchema(w http.ResponseWriter, r *http.Request) {
	schema, tr, err := s.deps.Plugins.ConfigSchema(chi.URLParam(r, "id"))
	if errors.Is(err, plugins.ErrNotFound) || (err == nil && len(schema) == 0) {
		notFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if tr == nil {
		tr = map[string]map[string]string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"schema": schema, "translations": tr})
}

// adminPutPluginConfig replaces the configuration (validated against the
// plugin's schema). The audit entry names the changed plugin only: values
// may be secrets.
func (s *server) adminPutPluginConfig(w http.ResponseWriter, r *http.Request) {
	var cfg json.RawMessage
	if !decodeJSON(w, r, &cfg) {
		return
	}
	id := chi.URLParam(r, "id")
	err := s.deps.Plugins.SetConfig(r.Context(), id, cfg)
	switch {
	case errors.Is(err, plugins.ErrNotFound):
		notFound(w, r)
		return
	case errors.Is(err, plugins.ErrInvalidConfig):
		msg := "invalid configuration"
		if detail := strings.TrimLeft(strings.TrimPrefix(err.Error(), plugins.ErrInvalidConfig.Error()), ": \n"); detail != "" {
			msg += ": " + detail
		}
		invalidInput(w, msg)
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "plugin.config", "plugin", id, "", nil)
	w.WriteHeader(http.StatusNoContent)
}
