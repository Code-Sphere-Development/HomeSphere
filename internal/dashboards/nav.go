package dashboards

import (
	"context"
	"database/sql"
	"sort"
	"strings"

	"smarthome/internal/policy"
)

// NavItem is one dashboard in a user's navigation. NavIcon is already
// resolved (own navigation icon, else the general icon). Visible says
// whether it shows in the sidebar / bottom bar.
type NavItem struct {
	DashboardID, Slug, Title, Icon, NavIcon string
	Visible                                 bool
	Position                                int
}

// Navigation is what a user (on one client) sees: all dashboards they may
// open, in order, and the dashboard to start on ("" if none can be opened).
type Navigation struct {
	Items            []NavItem
	StartDashboardID string
}

// NavPref sets visibility and/or position of one dashboard; nil fields are
// left to be inherited.
type NavPref struct {
	DashboardID string
	Visible     *bool
	Position    *int
}

type navValue struct {
	visible  *bool
	position *int
}

func loadNavPrefs(ctx context.Context, q queryer, userID, clientID string) (map[string]navValue, error) {
	var rows *sql.Rows
	var err error
	if clientID == "" {
		rows, err = q.QueryContext(ctx, `SELECT dashboard_id, visible, position FROM nav_prefs WHERE user_id = ? AND client_id IS NULL`, userID)
	} else {
		rows, err = q.QueryContext(ctx, `SELECT dashboard_id, visible, position FROM nav_prefs WHERE user_id = ? AND client_id = ?`, userID, clientID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]navValue{}
	for rows.Next() {
		var id string
		var vis, pos sql.NullInt64
		if err := rows.Scan(&id, &vis, &pos); err != nil {
			return nil, err
		}
		var v navValue
		if vis.Valid {
			b := vis.Int64 != 0
			v.visible = &b
		}
		if pos.Valid {
			p := int(pos.Int64)
			v.position = &p
		}
		out[id] = v
	}
	return out, rows.Err()
}

func loadStart(ctx context.Context, db *sql.DB, userID, clientID string) (string, error) {
	var id string
	var err error
	if clientID == "" {
		err = db.QueryRowContext(ctx, `SELECT dashboard_id FROM start_prefs WHERE user_id = ? AND client_id IS NULL`, userID).Scan(&id)
	} else {
		err = db.QueryRowContext(ctx, `SELECT dashboard_id FROM start_prefs WHERE user_id = ? AND client_id = ?`, userID, clientID).Scan(&id)
	}
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}

// Navigation resolves the navigation of the subject. Each field resolves
// separately: the value of the client (clientID, "" for none), else the
// user's, else the dashboard's default (show_in_sidebar, position). The
// order is by position, then standard order (templates in specification
// order, own ones alphabetically). A start dashboard the subject may not
// open is ignored: client value, user value, then the first openable
// dashboard (visible ones first).
func (s *Service) Navigation(ctx context.Context, sub policy.Subject, clientID string) (Navigation, error) {
	all, err := s.List(ctx)
	if err != nil {
		return Navigation{}, err
	}
	open, err := s.openable(ctx, KindDashboard, all, sub)
	if err != nil {
		return Navigation{}, err
	}
	userPrefs, err := loadNavPrefs(ctx, s.db, sub.UserID, "")
	if err != nil {
		return Navigation{}, err
	}
	clientPrefs := map[string]navValue{}
	if clientID != "" {
		if clientPrefs, err = loadNavPrefs(ctx, s.db, sub.UserID, clientID); err != nil {
			return Navigation{}, err
		}
	}
	type entry struct {
		d    Dashboard
		item NavItem
	}
	// A dashboard that came later (a new standard dashboard) has no entry in
	// the order the user or client arranged: it goes behind
	// everything they positioned instead of in among it.
	maxPos, anyPos := 0, false
	for _, p := range []map[string]navValue{userPrefs, clientPrefs} {
		for _, v := range p {
			if v.position != nil && (!anyPos || *v.position > maxPos) {
				maxPos, anyPos = *v.position, true
			}
		}
	}
	var entries []entry
	for _, d := range all { // standard order, so the stable sort below only needs the position
		if !open[d.ID] {
			continue
		}
		it := NavItem{DashboardID: d.ID, Slug: d.Slug, Title: d.Title, Icon: d.Icon, NavIcon: d.NavIcon,
			Visible: d.ShowInSidebar, Position: d.Position}
		if it.NavIcon == "" {
			it.NavIcon = d.Icon
		}
		placed := false
		for _, p := range []map[string]navValue{userPrefs, clientPrefs} { // later (client) wins
			if v, ok := p[d.ID]; ok {
				placed = true
				if v.visible != nil {
					it.Visible = *v.visible
				}
				if v.position != nil {
					it.Position = *v.position
				}
			}
		}
		if anyPos && !placed && it.Position <= maxPos {
			it.Position = maxPos + 1
		}
		entries = append(entries, entry{d, it})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].item.Position < entries[j].item.Position })
	nav := Navigation{Items: make([]NavItem, 0, len(entries))}
	for _, e := range entries {
		nav.Items = append(nav.Items, e.item)
	}
	for _, cid := range []string{clientID, ""} { // client value, then the user's (twice "" is harmless)
		id, err := loadStart(ctx, s.db.DB, sub.UserID, cid)
		if err != nil {
			return Navigation{}, err
		}
		if id != "" && open[id] {
			nav.StartDashboardID = id
			return nav, nil
		}
	}
	for _, it := range nav.Items {
		if it.Visible {
			nav.StartDashboardID = it.DashboardID
			return nav, nil
		}
	}
	if len(nav.Items) > 0 {
		nav.StartDashboardID = nav.Items[0].DashboardID
	}
	return nav, nil
}

// SetNavPrefs replaces the navigation settings of the user (clientID "") or
// of one of the user's clients. Only dashboards the subject may open can be
// named, once each (ErrInvalid otherwise). The caller checks that the client
// belongs to the user.
func (s *Service) SetNavPrefs(ctx context.Context, sub policy.Subject, clientID string, items []NavPref) error {
	all, err := s.List(ctx)
	if err != nil {
		return err
	}
	open, err := s.openable(ctx, KindDashboard, all, sub)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, it := range items {
		if !open[it.DashboardID] || seen[it.DashboardID] {
			return ErrInvalid
		}
		seen[it.DashboardID] = true
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM nav_prefs WHERE user_id = ? AND client_id IS NULLIF(?,'')`, sub.UserID, clientID); err != nil {
			return err
		}
		for _, it := range items {
			var vis, pos any
			if it.Visible != nil {
				vis = b2i(*it.Visible)
			}
			if it.Position != nil {
				pos = *it.Position
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO nav_prefs(user_id, client_id, dashboard_id, visible, position)
				VALUES (?, NULLIF(?,''), ?, ?, ?)`, sub.UserID, clientID, it.DashboardID, vis, pos); err != nil {
				if strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
					return ErrInvalid
				}
				return err
			}
		}
		return nil
	})
}

// SetStart sets the start dashboard of the user (clientID "") or of one of
// the user's clients; dashboardID "" removes it. A dashboard the subject may
// not open is ErrInvalid.
func (s *Service) SetStart(ctx context.Context, sub policy.Subject, clientID, dashboardID string) error {
	if dashboardID != "" {
		d, err := s.Get(ctx, dashboardID)
		if err != nil {
			if err == ErrNotFound {
				return ErrInvalid
			}
			return err
		}
		if !s.CanOpen(ctx, KindDashboard, d.ID, sub) {
			return ErrInvalid
		}
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM start_prefs WHERE user_id = ? AND client_id IS NULLIF(?,'')`, sub.UserID, clientID); err != nil {
			return err
		}
		if dashboardID == "" {
			return nil
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO start_prefs(user_id, client_id, dashboard_id) VALUES (?, NULLIF(?,''), ?)`,
			sub.UserID, clientID, dashboardID)
		return err
	})
}
