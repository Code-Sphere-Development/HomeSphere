package automations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"smarthome/internal/devices"
	"smarthome/internal/health"
)

// Default rules (spec 7): created disabled, once each, so that switching
// one on takes a click. Each has a flag (automation_flags); a deleted
// default stays deleted.
const (
	DefaultWaterLeak   = "water_leak"
	DefaultSmokeAlarm  = "smoke_alarm"
	DefaultDeviceStale = "device_stale"
	DefaultBatteryLow  = "battery_low"
	DefaultMassOutage  = "mass_outage"
	DefaultOpenAway    = "open_while_away"

	flagPrefix = "default:"
)

// DefaultCap is a capability the device-bound defaults can watch.
type DefaultCap struct {
	ID          string
	DisplayType devices.DisplayType
}

// DefaultsInput is what EnsureDefaults needs from outside: the owner of the
// rules (an enabled administrator), the capabilities present and the
// language of the notification texts (English for "en…", else German).
type DefaultsInput struct {
	OwnerUserID  string
	Locale       string
	Capabilities []DefaultCap
	// OnChange, if set, is called with the ID of a default rule that was
	// extended (the engine reloads it).
	OnChange func(ctx context.Context, ruleID string)
}

type defaultText struct{ name, desc, title, body string }

var defaultTexts = map[string]map[string]defaultText{
	"de": {
		DefaultWaterLeak: {"Wasserleck", "Kritische Meldung an Administratoren, sobald ein Wassermelder nass meldet.",
			"Wasserleck erkannt", "„{device}“ meldet Nässe."},
		DefaultDeviceStale: {"Gerät verstummt", "Meldung an Administratoren, wenn sich ein Gerät nicht mehr meldet.",
			"Gerät meldet sich nicht mehr", "„{device}“ hat sich länger als erwartet nicht gemeldet."},
		DefaultSmokeAlarm: {"Rauch- oder CO-Alarm", "Kritische Meldung an Administratoren, wenn ein Rauch- oder CO-Melder auslöst.",
			"Rauch- oder CO-Alarm", "„{device}“ hat ausgelöst."},
		DefaultBatteryLow: {"Batterie schwach", "Meldung an Administratoren, wenn eine Batterie schwach ist.",
			"Batterie schwach", "Bei „{device}“ ist die Batterie schwach."},
		DefaultMassOutage: {"Massenausfall", "Kritische Meldung an Administratoren bei einem Massenausfall.",
			"Massenausfall", "Viele Geräte eines Plugins sind gleichzeitig ausgefallen."},
		DefaultOpenAway: {"Tür/Fenster offen, niemand zu Hause", "Meldung an Administratoren, wenn eine Tür oder ein Fenster aufgeht, während niemand zu Hause ist.",
			"Tür oder Fenster offen", "„{device}“ wurde geöffnet, während niemand zu Hause ist."},
	},
	"en": {
		DefaultWaterLeak: {"Water leak", "Critical message to administrators when a water sensor reports wet.",
			"Water leak detected", "“{device}” reports moisture."},
		DefaultDeviceStale: {"Device gone quiet", "Message to administrators when a device stops reporting.",
			"Device stopped reporting", "“{device}” has not reported for longer than expected."},
		DefaultSmokeAlarm: {"Smoke or CO alarm", "Critical message to administrators when a smoke or CO detector goes off.",
			"Smoke or CO alarm", "“{device}” went off."},
		DefaultBatteryLow: {"Battery low", "Message to administrators when a battery is low.",
			"Battery low", "“{device}” has a low battery."},
		DefaultMassOutage: {"Mass outage", "Critical message to administrators on a mass outage.",
			"Mass outage", "Many devices of a plugin went down at once."},
		DefaultOpenAway: {"Door/window open, nobody home", "Message to administrators when a door or window opens while nobody is home.",
			"Door or window open", "“{device}” was opened while nobody is home."},
	},
}

// legacyBodies are message texts of earlier versions of the defaults
// (without the device's name). An unmodified default still carrying one
// gets the current text of the same language (refreshDefaultText).
var legacyBodies = map[string]map[string]string{
	DefaultWaterLeak:   {"de": "Ein Wassermelder meldet Nässe.", "en": "A water sensor reports moisture."},
	DefaultDeviceStale: {"de": "Ein Gerät hat sich länger als erwartet nicht gemeldet.", "en": "A device has not reported for longer than expected."},
	DefaultSmokeAlarm:  {"de": "Ein Rauch- oder CO-Melder hat ausgelöst.", "en": "A smoke or CO detector went off."},
	DefaultBatteryLow:  {"de": "Bei einem Gerät ist die Batterie schwach.", "en": "A device has a low battery."},
	DefaultOpenAway:    {"de": "Eine Tür oder ein Fenster wurde geöffnet, während niemand zu Hause ist.", "en": "A door or window was opened while nobody is home."},
}

var adminRecipients = &NotifyRecipients{Admins: true}

func defaultRule(id, locale, owner string, def EventDefinition) NewRule {
	t := defaultTexts["de"][id]
	if strings.HasPrefix(locale, "en") {
		t = defaultTexts["en"][id]
	}
	for i := range def.Actions {
		if def.Actions[i].Type == "notify" {
			def.Actions[i].Title, def.Actions[i].Body = t.title, t.body
		}
	}
	return NewRule{Name: t.name, Description: t.desc, Kind: KindEvent, OwnerUserID: owner,
		Definition: mustJSON(def), Origin: OriginManual}
}

func notifyNode(level, key string) Node {
	return Node{Type: "notify", Level: level, Key: key, Recipients: adminRecipients}
}

func healthDefault(id, locale, owner, kind, level string) NewRule {
	return defaultRule(id, locale, owner, EventDefinition{Version: DefinitionVersion,
		Triggers: []Node{{Type: "health", Kind: kind}},
		Actions:  []Node{notifyNode(level, flagPrefix+id)}})
}

// deviceDefault builds a rule triggered when one of caps turns "on"; away
// adds the condition that nobody is home. ok is false without capabilities
// (the default is then created once such devices exist).
func deviceDefault(id, locale, owner string, caps []string, away bool, level string) (NewRule, bool) {
	if len(caps) == 0 {
		return NewRule{}, false
	}
	def := EventDefinition{Version: DefinitionVersion, Actions: []Node{notifyNode(level, flagPrefix+id)}}
	// The message refers to the sensor that triggered, so a deleted sensor
	// among the others does not matter.
	def.Actions[0].TriggerCapability = true
	for _, c := range caps {
		def.Triggers = append(def.Triggers, Node{Type: "state", CapabilityID: c, To: "on"})
	}
	if away {
		def.Conditions = []Node{{Type: "presence", PersonID: "anyone", To: "absent"}}
	}
	return defaultRule(id, locale, owner, def), true
}

// EnsureDefaults creates the default rules (disabled) that were not created
// before. Rules without a device base (water, smoke and CO sensors, doors
// and windows)
// are created at the first call that finds such capabilities, one rule
// watching all of them. Without an owner nothing is created; call it again
// later. A deleted default is not created again.
func (s *Service) EnsureDefaults(ctx context.Context, in DefaultsInput) error {
	if in.OwnerUserID == "" {
		return nil
	}
	var water, smoke, openers []string
	for _, c := range in.Capabilities {
		switch c.DisplayType {
		case "water":
			water = append(water, c.ID)
		case "smoke", "co":
			smoke = append(smoke, c.ID)
		case "door", "window":
			openers = append(openers, c.ID)
		}
	}
	slices.Sort(water)
	slices.Sort(smoke)
	slices.Sort(openers)
	// The device-bound defaults grow with their sensors while intact.
	grows := map[string][]string{DefaultWaterLeak: water, DefaultSmokeAlarm: smoke, DefaultOpenAway: openers}
	build := []struct {
		id   string
		rule func() (NewRule, bool)
	}{
		{DefaultWaterLeak, func() (NewRule, bool) {
			return deviceDefault(DefaultWaterLeak, in.Locale, in.OwnerUserID, water, false, LevelCritical)
		}},
		{DefaultSmokeAlarm, func() (NewRule, bool) {
			return deviceDefault(DefaultSmokeAlarm, in.Locale, in.OwnerUserID, smoke, false, LevelCritical)
		}},
		{DefaultDeviceStale, func() (NewRule, bool) {
			return healthDefault(DefaultDeviceStale, in.Locale, in.OwnerUserID, health.KindStale, LevelWarning), true
		}},
		{DefaultBatteryLow, func() (NewRule, bool) {
			return healthDefault(DefaultBatteryLow, in.Locale, in.OwnerUserID, health.KindBatteryLow, LevelWarning), true
		}},
		{DefaultMassOutage, func() (NewRule, bool) {
			return healthDefault(DefaultMassOutage, in.Locale, in.OwnerUserID, health.KindMassOutage, LevelCritical), true
		}},
		{DefaultOpenAway, func() (NewRule, bool) {
			return deviceDefault(DefaultOpenAway, in.Locale, in.OwnerUserID, openers, true, LevelWarning)
		}},
	}
	// One default failing does not keep the others from being created.
	var errs []error
	for _, b := range build {
		n, ok := b.rule()
		flag := flagPrefix + b.id
		if !ok {
			continue
		}
		// Claim first: only the one that inserts the flag creates the rule.
		res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO automation_flags(name) VALUES (?)`, flag)
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c != 1 {
			if caps, ok := grows[b.id]; ok {
				if err := s.extendDefault(ctx, flag, caps, in.OnChange); err != nil {
					errs = append(errs, fmt.Errorf("automations: default rule %s: %w", b.id, err))
				}
			}
			if err := s.refreshDefaultText(ctx, b.id, in.OnChange); err != nil {
				errs = append(errs, fmt.Errorf("automations: default rule %s: %w", b.id, err))
			}
			continue
		}
		a, err := s.Create(ctx, n)
		if err != nil {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM automation_flags WHERE name = ?`, flag)
			errs = append(errs, fmt.Errorf("automations: default rule %s: %w", b.id, err))
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE automation_flags SET rule_id = ?, revision = ? WHERE name = ?`,
			a.ID, a.Revision, flag); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}

// DefaultRule returns the rule ID and revision recorded for a default (see
// the Default… constants); found is false if it was never created.
func (s *Service) DefaultRule(ctx context.Context, id string) (ruleID string, revision int, found bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT rule_id, revision FROM automation_flags WHERE name = ?`, flagPrefix+id).
		Scan(&ruleID, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	return ruleID, revision, err == nil, err
}

// extendDefault adds the capabilities no trigger of the default covers yet,
// as long as the rule is unmodified (revision as recorded). A deleted or
// modified default is left alone (see the automation_sensor_uncovered
// problem).
func (s *Service) extendDefault(ctx context.Context, flag string, caps []string, onChange func(context.Context, string)) error {
	var ruleID string
	var rev int
	err := s.db.QueryRowContext(ctx, `SELECT rule_id, revision FROM automation_flags WHERE name = ?`, flag).Scan(&ruleID, &rev)
	if err != nil || ruleID == "" {
		return err
	}
	a, err := s.Get(ctx, ruleID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.Revision != rev {
		return nil
	}
	var d EventDefinition
	if err := json.Unmarshal(a.Definition, &d); err != nil {
		return nil
	}
	// The intact default watches exactly the current sensors: triggers of
	// deleted ones go (they would fail validation), new ones are added.
	// Without any sensor left it stays as it is.
	if len(caps) == 0 {
		return nil
	}
	current := map[string]bool{}
	for _, c := range caps {
		current[c] = true
	}
	covered := map[string]bool{}
	kept := d.Triggers[:0:0]
	for _, t := range d.Triggers {
		if current[t.CapabilityID] {
			kept = append(kept, t)
			covered[t.CapabilityID] = true
		}
	}
	changed := len(kept) != len(d.Triggers)
	d.Triggers = kept
	for _, c := range caps {
		if !covered[c] {
			d.Triggers = append(d.Triggers, Node{Type: "state", CapabilityID: c, To: "on"})
			changed = true
		}
	}
	if !changed {
		return nil
	}
	updated, err := s.Update(ctx, a.ID, a.Revision, Patch{Definition: mustJSON(d)})
	if errors.Is(err, ErrRevisionConflict) || errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE automation_flags SET revision = ? WHERE name = ?`, updated.Revision, flag); err != nil {
		return err
	}
	if onChange != nil {
		onChange(ctx, a.ID)
	}
	return nil
}

// refreshDefaultText replaces an earlier version's message text of an
// unmodified default (revision as recorded) by the current one of the same
// language, so existing installations name the device too. A modified or
// deleted default is left alone.
func (s *Service) refreshDefaultText(ctx context.Context, id string, onChange func(context.Context, string)) error {
	legacy, ok := legacyBodies[id]
	if !ok {
		return nil
	}
	flag := flagPrefix + id
	var ruleID string
	var rev int
	err := s.db.QueryRowContext(ctx, `SELECT rule_id, revision FROM automation_flags WHERE name = ?`, flag).Scan(&ruleID, &rev)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && ruleID == "") {
		return nil
	}
	if err != nil {
		return err
	}
	a, err := s.Get(ctx, ruleID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || a.Revision != rev {
		return err
	}
	var d EventDefinition
	if json.Unmarshal(a.Definition, &d) != nil {
		return nil
	}
	changed := false
	for i := range d.Actions {
		if d.Actions[i].Type != "notify" {
			continue
		}
		for lang, body := range legacy {
			if d.Actions[i].Body == body {
				d.Actions[i].Body = defaultTexts[lang][id].body
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	updated, err := s.Update(ctx, a.ID, a.Revision, Patch{Definition: mustJSON(d)})
	if errors.Is(err, ErrRevisionConflict) || errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE automation_flags SET revision = ? WHERE name = ?`, updated.Revision, flag); err != nil {
		return err
	}
	if onChange != nil {
		onChange(ctx, a.ID)
	}
	return nil
}

// DefaultRuleIDs maps the IDs of the rules created as defaults to their
// default (the Default… constants), for marking them in the list.
func (s *Service) DefaultRuleIDs(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, rule_id FROM automation_flags WHERE rule_id <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, ruleID string
		if err := rows.Scan(&name, &ruleID); err != nil {
			return nil, err
		}
		out[ruleID] = strings.TrimPrefix(name, flagPrefix)
	}
	return out, rows.Err()
}
