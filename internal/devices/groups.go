package devices

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/policy"
)

// Groups (Spec 7.2 "Gruppen"): a group is a device with is_group = 1 and
// exactly one capability, created only by CreateGroup (administrators).
// Members are light or switch capabilities or other group capabilities;
// cycles are rejected. A group is either switchable (lights and switches) or
// a read-only contact group of window and door contacts (binary_sensor
// capabilities shown as window or door, see IsOpening); the two kinds are
// never mixed, nested groups included. Plugins never see groups: ingest, merge, assign and
// split refuse them.
//
// Type and state of a group are derived and stored on its capability:
//   - type is binary_sensor for a contact group (all members are opening
//     contacts or contact groups), else light if all members (recursively) are
//     shown as lights, else switch. A contact group has no commands and its
//     display type is derived: attributes.display_hint is door if all its
//     contacts are doors, else window (a display override wins). It is recomputed in the same transaction as every change that
//     can affect it (membership, display override, device category, plugin
//     display hints, members deleted) by syncGroupsTx.
//   - state is {"on", "on_count", "member_count"} over the direct members; a
//     member counts as on only while it is available and reports on=true
//     (unavailable is never "on"). For a contact group "on" means open: open
//     as soon as one visible member is open, "n of m open". Availability is available if at least one
//     member is, unknown if any member is unknown or there are no members,
//     else unavailable. It is recomputed when a member reports state
//     (propagateGroupStateTx) and on structural changes (syncGroupsTx).
//
// Groups have no grants of their own: the level on a group is the highest
// level on any of its members, and commands are checked per member.

const groupCapKey = "group"

// groupExtraCommands are offered by a group if at least one member supports
// them, and sent only to those members. turn_on, turn_off and toggle are
// always offered (all member types have them).
var groupExtraCommands = map[string]bool{"set_brightness": true, "set_color_temp": true, "set_color": true}

func groupMemberType(t CapType) bool { return t == CapLight || t == CapSwitch }

// IsOpening reports whether c, on a device of the given category, is an
// opening contact: a binary_sensor shown as window or door. It is the
// definition the opening lists, counters and the Sicherheit dashboard use
// and decides which capabilities a contact group takes.
func IsOpening(c Capability, deviceCategory string) bool {
	if c.Type != CapBinarySensor {
		return false
	}
	d := EffectiveDisplayType(c, deviceCategory)
	return d == "door" || d == "window"
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// groupGraph is the membership of all groups.
type groupGraph struct {
	members map[string][]string // group capability -> member capabilities, in order
	isGroup map[string]bool     // capability IDs of all group capabilities
	device  map[string]string   // group capability -> group device
	typ     map[string]CapType  // group capability -> its (derived) type
}

func loadGroupGraph(ctx context.Context, q querier) (groupGraph, error) {
	g := groupGraph{members: map[string][]string{}, isGroup: map[string]bool{}, device: map[string]string{}, typ: map[string]CapType{}}
	rows, err := q.QueryContext(ctx, `SELECT c.id, c.device_id, c.type FROM capabilities c JOIN devices d ON d.id = c.device_id
		WHERE d.is_group = 1 ORDER BY c.id`)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var id, dev, typ string
		if err := rows.Scan(&id, &dev, &typ); err != nil {
			rows.Close()
			return g, err
		}
		g.isGroup[id], g.device[id], g.typ[id] = true, dev, CapType(typ)
	}
	if err := closeRows(rows); err != nil {
		return g, err
	}
	if len(g.isGroup) == 0 {
		return g, nil
	}
	rows, err = q.QueryContext(ctx, `SELECT group_capability_id, member_capability_id FROM group_members
		ORDER BY group_capability_id, position, member_capability_id`)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var grp, m string
		if err := rows.Scan(&grp, &m); err != nil {
			rows.Close()
			return g, err
		}
		g.members[grp] = append(g.members[grp], m)
	}
	return g, closeRows(rows)
}

func closeRows(rows *sql.Rows) error {
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	return rows.Close()
}

// leaves returns the non-group capabilities reachable from capID (capID
// itself if it is no group), each once, in member order.
func (g groupGraph) leaves(capID string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		if !g.isGroup[id] {
			out = append(out, id)
			return
		}
		for _, m := range g.members[id] {
			walk(m)
		}
	}
	walk(capID)
	return out
}

// reaches reports whether target is from or reachable from it.
func (g groupGraph) reaches(from, target string) bool {
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(id string) bool {
		if id == target {
			return true
		}
		if seen[id] {
			return false
		}
		seen[id] = true
		for _, m := range g.members[id] {
			if walk(m) {
				return true
			}
		}
		return false
	}
	return walk(from)
}

// postOrder returns all group capabilities, members before the groups that
// contain them.
func (g groupGraph) postOrder() []string {
	var out []string
	state := map[string]int{} // 1 visiting, 2 done
	var walk func(string)
	walk = func(id string) {
		if state[id] != 0 {
			return
		}
		state[id] = 1
		for _, m := range g.members[id] {
			if g.isGroup[m] {
				walk(m)
			}
		}
		state[id] = 2
		out = append(out, id)
	}
	for id := range g.isGroup {
		walk(id)
	}
	return out
}

// groupLevel is the highest level on any leaf of the group.
func groupLevel(capID string, g groupGraph, levels map[string]policy.Level) policy.Level {
	best := policy.LevelNone
	for _, l := range g.leaves(capID) {
		if levels[l] > best {
			best = levels[l]
		}
	}
	return best
}

// visibleLeaves are the leaves of group capID (nested groups resolved)
// the actor can see; never nil, so it encodes as a list.
func visibleLeaves(capID string, g groupGraph, levels map[string]policy.Level) []string {
	out := []string{}
	for _, l := range g.leaves(capID) {
		if levels[l] >= policy.LevelView {
			out = append(out, l)
		}
	}
	return out
}

// CreateGroup creates a group device in the area (may be "") with the given
// members. displayType is the group's display override ("" for none) and
// must be compatible with the derived group type.
func (r *Registry) CreateGroup(ctx context.Context, name, areaID, displayType string, memberIDs []string) (Device, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Device{}, fmt.Errorf("%w: name required", ErrInvalid)
	}
	now := time.Now()
	d := Device{ID: ids.New(), Name: name, AreaID: areaID, IsGroup: true, CreatedAt: now.UTC()}
	capID := ids.New()
	eff := newEffects()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		var area any
		if areaID != "" {
			if err := areaExists(ctx, tx, areaID); err != nil {
				return err
			}
			area = areaID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO devices (id, name, area_id, is_group, created_at) VALUES (?,?,?,1,?)`,
			d.ID, name, area, ts(now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO capabilities (id, device_id, key, name, type, display_override, position)
			VALUES (?,?,?,?,?,?,0)`, capID, d.ID, groupCapKey, name, string(CapSwitch), displayType); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO capability_state (capability_id) VALUES (?)`, capID); err != nil {
			return err
		}
		if err := setGroupMembersTx(ctx, tx, capID, memberIDs); err != nil {
			return err
		}
		eff.device(d.ID)
		if err := syncGroupsTx(ctx, tx, eff); err != nil {
			return err
		}
		return checkGroupDisplayTx(ctx, tx, capID, displayType)
	})
	if err != nil {
		return Device{}, err
	}
	r.publish(eff)
	return d, nil
}

func checkGroupDisplayTx(ctx context.Context, tx *sql.Tx, capID, displayType string) error {
	if displayType == "" {
		return nil
	}
	var typ string
	if err := tx.QueryRowContext(ctx, `SELECT type FROM capabilities WHERE id = ?`, capID).Scan(&typ); err != nil {
		return err
	}
	if !DisplayCompatible(DisplayType(displayType), CapType(typ)) {
		return fmt.Errorf("%w: a %s group cannot be shown as %q", ErrInvalid, typ, displayType)
	}
	return nil
}

// groupCapabilityTx returns the capability of the group device groupID
// (ErrNotFound if it is no group).
func groupCapabilityTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, groupID string) (string, error) {
	var capID string
	err := q.QueryRowContext(ctx, `SELECT c.id FROM capabilities c JOIN devices d ON d.id = c.device_id
		WHERE d.id = ? AND d.is_group = 1`, groupID).Scan(&capID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return capID, err
}

// UpdateGroupMembers replaces the members of the group device groupID.
func (r *Registry) UpdateGroupMembers(ctx context.Context, groupID string, memberIDs []string) error {
	eff := newEffects()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		capID, err := groupCapabilityTx(ctx, tx, groupID)
		if err != nil {
			return err
		}
		if err := setGroupMembersTx(ctx, tx, capID, memberIDs); err != nil {
			return err
		}
		eff.device(groupID)
		return syncGroupsTx(ctx, tx, eff)
	})
	if err != nil {
		return err
	}
	r.publish(eff)
	return nil
}

// GroupMembers returns the member capability IDs of the group device
// groupID in their order.
func (r *Registry) GroupMembers(ctx context.Context, groupID string) ([]string, error) {
	capID, err := groupCapabilityTx(ctx, r.db, groupID)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT member_capability_id FROM group_members
		WHERE group_capability_id = ? ORDER BY position, member_capability_id`, capID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// setGroupMembersTx validates and stores the members of a group capability:
// at least one, no duplicates, each a light, switch, opening contact or
// group capability, no cycles (ErrGroupCycle), and not both switchable and
// contact members (a group is one or the other).
func setGroupMembersTx(ctx context.Context, tx *sql.Tx, groupCapID string, memberIDs []string) error {
	if len(memberIDs) == 0 {
		return fmt.Errorf("%w: %w: a group needs at least one member", ErrInvalid, ErrGroupEmpty)
	}
	g, err := loadGroupGraph(ctx, tx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	contacts, switchables := 0, 0
	for _, m := range memberIDs {
		if seen[m] {
			return fmt.Errorf("%w: %w: duplicate member %s", ErrInvalid, ErrGroupMember, m)
		}
		seen[m] = true
		if g.reaches(m, groupCapID) {
			return ErrGroupCycle
		}
		var category string
		c, err := scanCapability(tx.QueryRowContext(ctx, `SELECT `+capCols+`, d.category FROM capabilities c
			JOIN devices d ON d.id = c.device_id WHERE c.id = ?`, m), &category)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %w: unknown member %s", ErrInvalid, ErrGroupMember, m)
		}
		if err != nil {
			return err
		}
		switch {
		case g.isGroup[m]:
			if g.typ[m] == CapBinarySensor {
				contacts++
			} else {
				switchables++
			}
		case groupMemberType(c.Type):
			switchables++
		case c.Type == CapBinarySensor:
			if !IsOpening(c, category) {
				return fmt.Errorf("%w: %w: only binary_sensor capabilities shown as window or door can be group members", ErrInvalid, ErrGroupMember)
			}
			contacts++
		default:
			return fmt.Errorf("%w: %w: %s capabilities cannot be group members", ErrInvalid, ErrGroupMember, c.Type)
		}
	}
	if contacts > 0 && switchables > 0 {
		return fmt.Errorf("%w: %w: a group holds either lights and switches or windows and doors, not both", ErrInvalid, ErrGroupMember)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM group_members WHERE group_capability_id = ?`, groupCapID); err != nil {
		return err
	}
	for i, m := range memberIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO group_members (group_capability_id, member_capability_id, position)
			VALUES (?,?,?)`, groupCapID, m, i); err != nil {
			return err
		}
	}
	return nil
}

// leafDisplay holds what decides whether a non-group capability is shown as
// a light.
type leafDisplay struct {
	c        Capability
	category string
}

// syncGroupsTx recomputes type and state of every group, members first,
// and records the changes in eff (device change for a new type, state event
// for a new state). Without groups it costs one query.
func syncGroupsTx(ctx context.Context, tx *sql.Tx, eff *effects) error {
	g, err := loadGroupGraph(ctx, tx)
	if err != nil || len(g.isGroup) == 0 {
		return err
	}
	leaves := map[string]leafDisplay{}
	rows, err := tx.QueryContext(ctx, `SELECT `+capCols+`, d.category FROM capabilities c JOIN devices d ON d.id = c.device_id
		WHERE d.is_group = 0 AND c.id IN (SELECT member_capability_id FROM group_members)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var l leafDisplay
		if l.c, err = scanCapability(rows, &l.category); err != nil {
			rows.Close()
			return err
		}
		leaves[l.c.ID] = l
	}
	if err := closeRows(rows); err != nil {
		return err
	}
	isLight, isContact := map[string]bool{}, map[string]bool{}
	now := time.Now()
	for _, grp := range g.postOrder() {
		ms := g.members[grp]
		light, contact := len(ms) > 0, len(ms) > 0
		opening := true // every member is an opening contact (or contact group)
		for _, m := range ms {
			if g.isGroup[m] {
				light = light && isLight[m]
				contact = contact && isContact[m]
				continue
			}
			l, ok := leaves[m]
			light = light && ok && EffectiveDisplayType(l.c, l.category) == "light"
			contact = contact && ok && l.c.Type == CapBinarySensor
			opening = opening && ok && IsOpening(l.c, l.category)
		}
		// A contact group stays one while a member stops being shown as
		// window or door (the group is not turned into a switch group
		// holding sensors); it is created and changed only with openings.
		contact = contact && (opening || g.typ[grp] == CapBinarySensor)
		isLight[grp], isContact[grp] = light && !contact, contact
		typ := CapSwitch
		switch {
		case contact:
			typ = CapBinarySensor
		case light:
			typ = CapLight
		}
		res, err := tx.ExecContext(ctx, `UPDATE capabilities SET type = ? WHERE id = ? AND type <> ?`, string(typ), grp, string(typ))
		if err != nil {
			return err
		}
		changed, _ := res.RowsAffected()
		hint := ""
		if contact {
			hint = contactHint(g.leaves(grp), leaves)
		}
		if n, err := setGroupHintTx(ctx, tx, grp, hint); err != nil {
			return err
		} else if n > 0 {
			changed++
		}
		if changed > 0 {
			eff.device(g.device[grp])
		}
		ev, evChanged, err := recomputeGroupStateTx(ctx, tx, grp, g.device[grp], now)
		if err != nil {
			return err
		}
		if evChanged {
			eff.states = append(eff.states, ev)
		}
	}
	return nil
}

// contactHint is the automatic display type of a contact group: door if all
// its contacts are doors, else window.
func contactHint(leafIDs []string, leaves map[string]leafDisplay) string {
	for _, id := range leafIDs {
		if l, ok := leaves[id]; !ok || EffectiveDisplayType(l.c, l.category) != "door" {
			return "window"
		}
	}
	return "door"
}

// setGroupHintTx stores the derived display hint of a group capability in
// its attributes ("" removes it; groups that never had one stay untouched)
// and returns the number of rows changed.
func setGroupHintTx(ctx context.Context, tx *sql.Tx, capID, hint string) (int64, error) {
	var res sql.Result
	var err error
	if hint == "" {
		res, err = tx.ExecContext(ctx, `UPDATE capabilities SET attributes = '{}' WHERE id = ? AND attributes <> '{}'`, capID)
	} else {
		b, _ := json.Marshal(map[string]string{"display_hint": hint})
		res, err = tx.ExecContext(ctx, `UPDATE capabilities SET attributes = ? WHERE id = ? AND attributes <> ?`, string(b), capID, string(b))
	}
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// propagateGroupStateTx recomputes the state of the groups containing capID
// and, where it changed, of the groups containing those. It returns the
// state events to publish after commit.
func propagateGroupStateTx(ctx context.Context, tx *sql.Tx, capID string, at time.Time) ([]StateEvent, error) {
	var out []StateEvent
	queue := []string{capID}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		rows, err := tx.QueryContext(ctx, `SELECT gm.group_capability_id, c.device_id FROM group_members gm
			JOIN capabilities c ON c.id = gm.group_capability_id
			WHERE gm.member_capability_id = ? ORDER BY gm.group_capability_id`, id)
		if err != nil {
			return nil, err
		}
		type parent struct{ capID, devID string }
		var parents []parent
		for rows.Next() {
			var p parent
			if err := rows.Scan(&p.capID, &p.devID); err != nil {
				rows.Close()
				return nil, err
			}
			parents = append(parents, p)
		}
		if err := closeRows(rows); err != nil {
			return nil, err
		}
		for _, p := range parents {
			ev, changed, err := recomputeGroupStateTx(ctx, tx, p.capID, p.devID, at)
			if err != nil {
				return nil, err
			}
			if changed {
				out = append(out, ev)
				queue = append(queue, p.capID)
			}
		}
	}
	return out, nil
}

// groupReport is the derived reported value of a group.
type groupReport struct {
	On          bool `json:"on"`
	OnCount     int  `json:"on_count"`
	MemberCount int  `json:"member_count"`
	// Brightness is the average (percent, rounded) of the members that are
	// on and report one; ColorTemp the average (Kelvin) when every member
	// that is on reports it. Both are left out otherwise, so a group slider
	// starts at the level of its lamps instead of at 0.
	Brightness *int `json:"brightness,omitempty"`
	ColorTemp  *int `json:"color_temp,omitempty"`
}

// levelAvg collects brightness and colour temperature over the members of a
// group (see groupReport).
type levelAvg struct {
	on, bN, ctN int
	bSum, ctSum float64
}

// add takes the reported value of an available member.
func (a *levelAvg) add(reported []byte) {
	var v struct {
		On         bool     `json:"on"`
		Brightness *float64 `json:"brightness"`
		ColorTemp  *float64 `json:"color_temp"`
	}
	if len(reported) == 0 || json.Unmarshal(reported, &v) != nil || !v.On {
		return
	}
	a.on++
	if v.Brightness != nil {
		a.bN++
		a.bSum += *v.Brightness
	}
	if v.ColorTemp != nil {
		a.ctN++
		a.ctSum += *v.ColorTemp
	}
}

// fill sets the averages on rep.
func (a *levelAvg) fill(rep *groupReport) {
	if a.bN > 0 {
		b := int(math.Round(a.bSum / float64(a.bN)))
		rep.Brightness = &b
	}
	if a.ctN > 0 && a.ctN == a.on {
		c := int(math.Round(a.ctSum / float64(a.ctN)))
		rep.ColorTemp = &c
	}
}

// reportedOn reports whether a reported value says {"on": true}.
func reportedOn(reported sql.NullString) bool {
	if !reported.Valid {
		return false
	}
	var v struct {
		On bool `json:"on"`
	}
	return json.Unmarshal([]byte(reported.String), &v) == nil && v.On
}

// recomputeGroupStateTx derives the state of a group capability from the
// stored states of its direct members and stores it if it changed.
func recomputeGroupStateTx(ctx context.Context, tx *sql.Tx, groupCapID, groupDevID string, at time.Time) (StateEvent, bool, error) {
	// Members of a disabled device are ignored.
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(s.availability, 'unknown'), s.reported FROM group_members gm
		LEFT JOIN capability_state s ON s.capability_id = gm.member_capability_id
		JOIN capabilities mc ON mc.id = gm.member_capability_id JOIN devices md ON md.id = mc.device_id
		WHERE gm.group_capability_id = ? AND md.disabled = 0`, groupCapID)
	if err != nil {
		return StateEvent{}, false, err
	}
	var rep groupReport
	var avg levelAvg
	anyAvail, anyUnknown := false, false
	for rows.Next() {
		var (
			avail    string
			reported sql.NullString
		)
		if err := rows.Scan(&avail, &reported); err != nil {
			rows.Close()
			return StateEvent{}, false, err
		}
		rep.MemberCount++
		switch Availability(avail) {
		case AvailAvailable:
			anyAvail = true
			if reportedOn(reported) {
				rep.OnCount++
			}
			if reported.Valid {
				avg.add([]byte(reported.String))
			}
		case AvailUnknown:
			anyUnknown = true
		}
	}
	if err := closeRows(rows); err != nil {
		return StateEvent{}, false, err
	}
	rep.On = rep.OnCount > 0
	avg.fill(&rep)
	avail := AvailUnavailable
	switch {
	case anyAvail:
		avail = AvailAvailable
	case anyUnknown || rep.MemberCount == 0:
		avail = AvailUnknown
	}
	b, err := json.Marshal(rep)
	if err != nil {
		return StateEvent{}, false, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE capability_state SET availability = ?, reported = ?, reported_at = ?, last_seen_at = ?
		WHERE capability_id = ? AND (availability <> ? OR reported IS NULL OR reported <> ?)`,
		string(avail), string(b), ts(at), ts(at), groupCapID, string(avail), string(b))
	if err != nil {
		return StateEvent{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return StateEvent{}, false, nil
	}
	ev := StateEvent{CapabilityID: groupCapID, DeviceID: groupDevID}
	ev.State, err = scanState(tx.QueryRowContext(ctx, `SELECT `+stateCols+` FROM capability_state s WHERE s.capability_id = ?`, groupCapID))
	return ev, err == nil, err
}

// GroupPatch changes a group; nil fields stay as they are. AreaID points to
// "" to remove the area, DisplayType to "" to remove the display override.
type GroupPatch struct {
	Name        *string
	AreaID      *string
	DisplayType *string
	MemberIDs   *[]string
}

// UpdateGroup changes name, area, display type and members of the group
// device groupID in one transaction: an invalid part (unknown area,
// invalid members, incompatible display type) changes nothing.
func (r *Registry) UpdateGroup(ctx context.Context, groupID string, p GroupPatch) error {
	if p.Name != nil && strings.TrimSpace(*p.Name) == "" {
		return fmt.Errorf("%w: name required", ErrInvalid)
	}
	eff := newEffects()
	err := r.txFx(ctx, eff, func(tx *sql.Tx) error {
		capID, err := groupCapabilityTx(ctx, tx, groupID)
		if err != nil {
			return err
		}
		if p.Name != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET name=? WHERE id=?`, strings.TrimSpace(*p.Name), groupID); err != nil {
				return err
			}
		}
		if p.AreaID != nil {
			var area any
			if *p.AreaID != "" {
				if err := areaExists(ctx, tx, *p.AreaID); err != nil {
					return err
				}
				area = *p.AreaID
			}
			if _, err := tx.ExecContext(ctx, `UPDATE devices SET area_id=?, area_from_import=0 WHERE id=?`, area, groupID); err != nil {
				return err
			}
		}
		if p.MemberIDs != nil {
			if err := setGroupMembersTx(ctx, tx, capID, *p.MemberIDs); err != nil {
				return err
			}
		}
		if p.DisplayType != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE capabilities SET display_override=? WHERE id=?`, *p.DisplayType, capID); err != nil {
				return err
			}
		}
		eff.device(groupID)
		if err := syncGroupsTx(ctx, tx, eff); err != nil {
			return err
		}
		var display string
		if err := tx.QueryRowContext(ctx, `SELECT display_override FROM capabilities WHERE id=?`, capID).Scan(&display); err != nil {
			return err
		}
		return checkGroupDisplayTx(ctx, tx, capID, display)
	})
	if err != nil {
		return err
	}
	r.publish(eff)
	return nil
}
