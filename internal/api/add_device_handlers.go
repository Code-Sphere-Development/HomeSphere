package api

import (
	"net/http"
	"net/url"
	"sort"
	"strings"

	"smarthome/internal/plugins"
)

// The statuses of an entry of the "Gerät hinzufügen" dialog.
const (
	addDeviceReady    = "ready"     // the plugin runs: its page can add devices
	addDeviceNotReady = "not_ready" // enabled but not running (Reason says why)
	addDeviceDisabled = "disabled"  // the plugin is not enabled: Href leads to where it is enabled
)

// addDeviceFrom marks a link opened from the dialog (?from=add): the back
// link of the target page then leads to the Integrationen tab.
const addDeviceFrom = "from=add"

// pluginsAdminPage is where plugins are enabled (Verwaltung › Erweiterungen › Plugins).
const pluginsAdminPage = "/admin/plugins"

// addDeviceOption is one entry of the central "Gerät hinzufügen" dialog:
// a plugin's ui.add_device page or a core page (ID "core:…").
type addDeviceOption struct {
	ID          string                `json:"id"`
	PluginID    string                `json:"plugin_id"` // the plugin the entry depends on
	Title       plugins.LocalizedText `json:"title"`
	Description plugins.LocalizedText `json:"description"`
	Icon        string                `json:"icon"`
	Href        string                `json:"href"`
	LogoURL     string                `json:"logo_url,omitempty"` // the plugin's logo, "" = none
	Status      string                `json:"status"`
	// PluginStatus and Reason: the plugin's own status and last error
	// (for not_ready entries; Reason may be empty).
	PluginStatus string `json:"plugin_status"`
	Reason       string `json:"reason"`
}

// haImportOption is the core entry for the migration from Home Assistant;
// it depends on the bridge plugin (haPluginID).
var haImportOption = addDeviceOption{
	ID:       "core:ha-import",
	PluginID: haPluginID,
	Title:    plugins.LocalizedText{"de": "Aus Home Assistant übernehmen", "en": "Take over from Home Assistant"},
	Description: plugins.LocalizedText{
		"de": "Automationen übernehmen – die Geräte kommen über die Home-Assistant-Brücke",
		"en": "Take over automations – the devices come through the Home Assistant bridge"},
	Icon: "mdi:home-import-outline",
	Href: "/admin/ha-import",
}

// adminAddDeviceOptions lists the ways to add a device: the add_device
// pages of the plugins and the core's HA import, enabled ones first, each
// part by title in the user's language. A disabled plugin's entry leads to
// the plugin list (to enable it) unless it asks to be hidden then
// (only_enabled); the HA import is offered only with the bridge plugin
// installed.
func (s *server) adminAddDeviceOptions(w http.ResponseWriter, r *http.Request) {
	lang := authFrom(r.Context()).user.Locale
	out := []addDeviceOption{}
	for _, p := range s.deps.Plugins.List(r.Context()) {
		if a := p.Manifest.UI.AddDevice; a != nil {
			if !p.Enabled && a.OnlyEnabled {
				continue
			}
			o := addDeviceOption{ID: p.ID, PluginID: p.ID, Title: a.Title, Description: a.Description, Icon: a.Icon, LogoURL: logoURL(p.Manifest),
				Href: "/p/" + url.PathEscape(p.ID) + "/" + url.PathEscape(a.Page)}
			out = append(out, withPluginStatus(o, p))
		}
		if p.ID == haPluginID && s.deps.Automations != nil {
			out = append(out, withPluginStatus(haImportOption, p))
		}
	}
	key := func(o addDeviceOption) string { return strings.ToLower(o.Title.In(lang)) }
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if da, db := a.Status == addDeviceDisabled, b.Status == addDeviceDisabled; da != db {
			return db
		}
		if ka, kb := key(a), key(b); ka != kb {
			return ka < kb
		}
		return a.ID < b.ID
	})
	writeJSON(w, http.StatusOK, map[string]any{"options": out})
}

// withPluginStatus sets the entry's status from its plugin's: an enabled
// plugin's entry opens its page (marked as opened from the dialog), a
// disabled one's the plugin list.
func withPluginStatus(o addDeviceOption, p plugins.PluginStatus) addDeviceOption {
	o.PluginStatus = p.Status
	switch {
	case !p.Enabled:
		o.Status, o.Href = addDeviceDisabled, pluginsAdminPage
	case p.Status == plugins.StatusReady:
		o.Status, o.Href = addDeviceReady, o.Href+"?"+addDeviceFrom
	default:
		o.Status, o.Href, o.Reason = addDeviceNotReady, o.Href+"?"+addDeviceFrom, p.LastError
	}
	return o
}
