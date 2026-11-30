package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Recipient groups (not the device groups): named sets of users and
// devices a notification can be addressed to. Members that no longer exist
// stay listed and are skipped on delivery.

// Member kinds of a recipient group.
const (
	MemberUser   = "user"
	MemberDevice = "device"
)

// MaxGroupName is the longest group name (characters).
const MaxGroupName = 60

var (
	// ErrGroupNotFound: no recipient group with that ID.
	ErrGroupNotFound = errors.New("notify: recipient group not found")
	// ErrGroupName: the name is empty, too long or taken.
	ErrGroupName = errors.New("notify: invalid or taken group name")
)

// Member is a user or device of a recipient group.
type Member struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Group is a recipient group with its members (users first, then devices,
// each by ID).
type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []Member `json:"members"`
}

// ListGroups returns the recipient groups by name.
func (n *Notifier) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := n.cfg.DB.QueryContext(ctx, `SELECT id, name FROM notify_groups ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	var out []Group
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Members, err = n.members(ctx, n.cfg.DB, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetGroup returns one recipient group.
func (n *Notifier) GetGroup(ctx context.Context, id string) (Group, error) {
	g := Group{ID: id}
	err := n.cfg.DB.QueryRowContext(ctx, `SELECT name FROM notify_groups WHERE id = ?`, id).Scan(&g.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, ErrGroupNotFound
	}
	if err != nil {
		return Group{}, err
	}
	g.Members, err = n.members(ctx, n.cfg.DB, id)
	return g, err
}

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func (n *Notifier) members(ctx context.Context, q queryer, id string) ([]Member, error) {
	rows, err := q.QueryContext(ctx, `SELECT kind, member_id FROM notify_group_members WHERE group_id = ?
		ORDER BY CASE kind WHEN 'user' THEN 0 ELSE 1 END, member_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.Kind, &m.ID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// cleanGroup checks name and members and drops duplicate members.
func cleanGroup(name string, members []Member) (string, []Member, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxGroupName {
		return "", nil, fmt.Errorf("%w: 1 to %d characters", ErrGroupName, MaxGroupName)
	}
	var out []Member
	for _, m := range members {
		m.ID = strings.TrimSpace(m.ID)
		if (m.Kind != MemberUser && m.Kind != MemberDevice) || m.ID == "" {
			return "", nil, fmt.Errorf("%w: member kind %q or ID empty", ErrInvalid, m.Kind)
		}
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return name, out, nil
}

// CreateGroup adds a recipient group.
func (n *Notifier) CreateGroup(ctx context.Context, name string, members []Member) (Group, error) {
	name, members, err := cleanGroup(name, members)
	if err != nil {
		return Group{}, err
	}
	id := ids.New()
	err = n.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notify_groups(id, name, created_at) VALUES (?,?,?)`,
			id, name, store.FormatTime(n.cfg.Clock.Now())); err != nil {
			return nameTaken(err)
		}
		return putMembers(ctx, tx, id, members)
	})
	if err != nil {
		return Group{}, err
	}
	return n.GetGroup(ctx, id)
}

// UpdateGroup replaces name and members of a recipient group.
func (n *Notifier) UpdateGroup(ctx context.Context, id, name string, members []Member) (Group, error) {
	name, members, err := cleanGroup(name, members)
	if err != nil {
		return Group{}, err
	}
	err = n.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE notify_groups SET name = ? WHERE id = ?`, name, id)
		if err != nil {
			return nameTaken(err)
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return ErrGroupNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM notify_group_members WHERE group_id = ?`, id); err != nil {
			return err
		}
		return putMembers(ctx, tx, id, members)
	})
	if err != nil {
		return Group{}, err
	}
	return n.GetGroup(ctx, id)
}

// DeleteGroup removes a recipient group. Automations naming it keep the ID
// and send to the remaining recipients (or to nobody: ErrNoRecipients).
func (n *Notifier) DeleteGroup(ctx context.Context, id string) error {
	res, err := n.cfg.DB.ExecContext(ctx, `DELETE FROM notify_groups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return ErrGroupNotFound
	}
	return nil
}

func putMembers(ctx context.Context, tx *sql.Tx, id string, members []Member) error {
	for _, m := range members {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notify_group_members(group_id, kind, member_id) VALUES (?,?,?)`,
			id, m.Kind, m.ID); err != nil {
			return err
		}
	}
	return nil
}

func nameTaken(err error) error {
	if strings.Contains(err.Error(), "UNIQUE") {
		return fmt.Errorf("%w: the name is taken", ErrGroupName)
	}
	return err
}

// groupMembers returns the user and device IDs of the given groups
// (unknown groups add nothing), each sorted and without duplicates.
func (n *Notifier) groupMembers(ctx context.Context, groupIDs []string) (users, devices []string, err error) {
	for _, id := range groupIDs {
		ms, err := n.members(ctx, n.cfg.DB, id)
		if err != nil {
			return nil, nil, err
		}
		for _, m := range ms {
			if m.Kind == MemberUser {
				users = append(users, m.ID)
			} else {
				devices = append(devices, m.ID)
			}
		}
	}
	slices.Sort(users)
	slices.Sort(devices)
	return slices.Compact(users), slices.Compact(devices), nil
}
