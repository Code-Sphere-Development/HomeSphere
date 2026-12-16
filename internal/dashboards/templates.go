// Package dashboards holds dashboards, their access lists, the standard
// dashboard templates (generated at run time from the visible devices),
// stored layouts per form factor and the per-user / per-client navigation.
// Which devices a user sees is decided by devices.Registry; this package
// never reads devices itself.
package dashboards

import "smarthome/internal/devices"

// Template ids (Spec 7.13), in the order of the specification.
const (
	TemplateLighting = "lighting"
	TemplateEnergy   = "energy"
	TemplateTodo     = "todo"
	TemplateCalendar = "calendar"
	TemplateMedia    = "media"
	TemplateSecurity = "security"
	TemplateClimate  = "climate"
	TemplateCovers   = "covers"
	TemplateHealth   = "health"
	TemplateMap      = "map"
)

// Template is a standard dashboard. Title is the German default (the web UI
// translates by ID). Unavailable templates need functions that come later
// and cannot be created yet.
type Template struct {
	ID, Title, Icon string
	Available       bool
	// shows lists the display types whose capabilities fill the dashboard.
	shows map[devices.DisplayType]bool
}

func set(d ...devices.DisplayType) map[devices.DisplayType]bool {
	m := make(map[devices.DisplayType]bool, len(d))
	for _, x := range d {
		m[x] = true
	}
	return m
}

var templates = []Template{
	{ID: TemplateLighting, Title: "Beleuchtung", Icon: "mdi:lightbulb-group", Available: true, shows: set("light")},
	{ID: TemplateEnergy, Title: "Energie", Icon: "mdi:lightning-bolt", Available: true},
	{ID: TemplateTodo, Title: "Aufgaben", Icon: "mdi:checkbox-marked-outline", Available: true},
	{ID: TemplateCalendar, Title: "Kalender", Icon: "mdi:calendar", Available: true},
	{ID: TemplateMedia, Title: "Medien", Icon: "mdi:television-play", Available: true, shows: set("media_player")},
	{ID: TemplateSecurity, Title: "Sicherheit", Icon: "mdi:shield-home", Available: true,
		shows: set("lock", "alarm", "camera", "door", "window", "motion", "water", "smoke", "co", "garage", "gate")},
	{ID: TemplateClimate, Title: "Raumklima", Icon: "mdi:thermostat", Available: true,
		shows: set("climate", "fan", "temperature", "humidity", "air_quality", "heating")},
	{ID: TemplateCovers, Title: "Rollläden", Icon: "mdi:window-shutter", Available: true,
		shows: set("cover", "shade", "blind", "curtain", "awning", "window_cover")},
	{ID: TemplateHealth, Title: "Wartung/Health", Icon: "mdi:heart-pulse", Available: true},
	{ID: TemplateMap, Title: "Karte", Icon: "mdi:map", Available: true},
}

// defaultTemplates are created on the first start. Installations that
// started before a template was added get Aufgaben and Kalender from the
// template picker; templates in lateDefaults (Energie, Rollläden, Karte) are created
// on them once.
var defaultTemplates = []string{TemplateLighting, TemplateEnergy, TemplateTodo, TemplateCalendar, TemplateMedia, TemplateSecurity, TemplateClimate, TemplateCovers, TemplateHealth, TemplateMap}

// followsViewer tells the templates whose dashboards follow each viewer's
// rights on something besides devices (task lists, calendars) and are open
// to whoever sees one (SetTemplateAudience): they are neither converted
// nor exported as templates, which would lose that rule.
func followsViewer(id string) bool { return id == TemplateTodo || id == TemplateCalendar }

// Templates returns all templates in specification order.
func Templates() []Template { return append([]Template(nil), templates...) }

// LookupTemplate returns the template with the given id.
func LookupTemplate(id string) (Template, bool) {
	for _, t := range templates {
		if t.ID == id {
			return t, true
		}
	}
	return Template{}, false
}

func templateIndex(id string) int {
	for i, t := range templates {
		if t.ID == id {
			return i
		}
	}
	return len(templates)
}
