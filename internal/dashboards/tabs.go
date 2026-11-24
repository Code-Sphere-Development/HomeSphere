package dashboards

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// CodeInvalidTabs is the code of a refused tab list (API: 400).
const CodeInvalidTabs = "invalid_input"

const maxTabTitleLen = 40

// Tab is a tab of a dashboard. A dashboard without stored tabs has one
// implicit tab MainTab with no title.
type Tab struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon"`
}

func implicitTabs() []Tab { return []Tab{{ID: MainTab}} }

func tabsOf(ctx context.Context, q queryer, dashboardID string) ([]Tab, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, title, icon FROM dashboard_tabs WHERE dashboard_id = ? ORDER BY position, id`, dashboardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Tab{}
	for rows.Next() {
		var t Tab
		if err := rows.Scan(&t.ID, &t.Title, &t.Icon); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return implicitTabs(), nil
	}
	return out, nil
}

// Tabs returns the tabs of a dashboard in order; without stored tabs the
// implicit one (MainTab, no title). A missing dashboard gives ErrNotFound.
func (s *Service) Tabs(ctx context.Context, dashboardID string) ([]Tab, error) {
	if _, err := s.Get(ctx, dashboardID); err != nil {
		return nil, err
	}
	return tabsOf(ctx, s.db, dashboardID)
}

// normalizeTabs maps the tabs of l onto tabs: the order comes from tabs, a
// missing tab is added empty, an unknown one is dropped.
func normalizeTabs(l LayoutV2, tabs []Tab) LayoutV2 {
	have := map[string]TabV3{}
	for _, t := range l.Tabs {
		have[t.ID] = t
	}
	out := make([]TabV3, 0, len(tabs))
	for _, tab := range tabs {
		t, ok := have[tab.ID]
		if !ok {
			t = TabV3{ID: tab.ID}
		}
		if t.Subheader == nil {
			t.Subheader = []SubWidget{}
		}
		if t.Sections == nil {
			t.Sections = []SectionV2{}
		}
		out = append(out, t)
	}
	l.Tabs = out
	return l
}

func validateTabs(tabs []Tab) error {
	if len(tabs) > MaxTabs {
		return layoutErr(CodeInvalidTabs, "tabs: at most %d tabs", MaxTabs)
	}
	seen := map[string]bool{}
	for i, t := range tabs {
		switch {
		case !tabIDPattern.MatchString(t.ID):
			return layoutErr(CodeInvalidTabs, "tabs[%d].id: must match [a-z0-9-]{1,32}", i)
		case seen[t.ID]:
			return layoutErr(CodeInvalidTabs, "tabs[%d].id: %q is used twice", i, t.ID)
		case strings.TrimSpace(t.Title) == "" || len([]rune(t.Title)) > maxTabTitleLen:
			return layoutErr(CodeInvalidTabs, "tabs[%d].title: 1 to %d characters", i, maxTabTitleLen)
		case len([]rune(t.Icon)) > maxIconLen:
			return layoutErr(CodeInvalidTabs, "tabs[%d].icon: at most %d characters", i, maxIconLen)
		}
		seen[t.ID] = true
	}
	return nil
}

// SetTabs replaces the tabs of an own dashboard; the order is the
// position, an empty list means the implicit single tab. The content of a
// removed tab is deleted from all stored layouts, and every layout that
// changed gets a new revision (so open editors get ErrLayoutConflict), all
// in one transaction. A bad list is a *LayoutError (code invalid_input), a
// template dashboard one with code template_dashboard, a missing dashboard
// ErrNotFound.
func (s *Service) SetTabs(ctx context.Context, dashboardID string, tabs []Tab) error {
	d, err := s.Get(ctx, dashboardID)
	if err != nil {
		return err
	}
	if d.Template != "" {
		return layoutErr(CodeTemplateReadOnly, "a standard dashboard has no own tabs; convert it first")
	}
	if err := validateTabs(tabs); err != nil {
		return err
	}
	keepTabs := tabs
	if len(keepTabs) == 0 {
		keepTabs = implicitTabs()
	}
	keep := map[string]bool{}
	for _, t := range keepTabs {
		keep[t.ID] = true
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM dashboard_tabs WHERE dashboard_id = ?`, dashboardID); err != nil {
			return err
		}
		for i, t := range tabs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO dashboard_tabs(dashboard_id, id, title, icon, position) VALUES (?,?,?,?,?)`,
				dashboardID, t.ID, strings.TrimSpace(t.Title), t.Icon, i); err != nil {
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT form_factor, layout_json FROM dashboard_layouts WHERE dashboard_id = ?`, dashboardID)
		if err != nil {
			return err
		}
		type upd struct{ ff, raw string }
		var todo []upd
		for rows.Next() {
			var ff, raw string
			if err := rows.Scan(&ff, &raw); err != nil {
				rows.Close()
				return err
			}
			l, err := ParseLayout(raw)
			if err != nil {
				rows.Close()
				return fmt.Errorf("dashboards: layout %s/%s: %w", dashboardID, ff, err)
			}
			kept := make([]TabV3, 0, len(l.Tabs))
			for _, t := range l.Tabs {
				if keep[t.ID] {
					kept = append(kept, t)
				}
			}
			if len(kept) == len(l.Tabs) {
				continue
			}
			l.Tabs = kept
			nr, err := json.Marshal(storable(l))
			if err != nil {
				rows.Close()
				return err
			}
			todo = append(todo, upd{ff, string(nr)})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, u := range todo {
			if _, err := tx.ExecContext(ctx, `UPDATE dashboard_layouts SET layout_json = ?, revision = revision + 1 WHERE dashboard_id = ? AND form_factor = ?`,
				u.raw, dashboardID, u.ff); err != nil {
				return err
			}
		}
		return nil
	})
}
