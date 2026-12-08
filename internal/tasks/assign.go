package tasks

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"smarthome/internal/provider"
	"smarthome/internal/store"
)

// Automatic assignment of the tasks of plugin lists. A source may name the
// responsible person of an item (provider.TaskAssignee: e-mail and/or name).
// The core assigns the task to a user when exactly one user matches:
//
//  1. the e-mail, ignoring case, against the users' e-mail addresses (the
//     primary and the additional ones) and, as a fallback for accounts without
//     any address, the user name (names like "anna@example.org" are common);
//     several matches stop here (ambiguous);
//  2. else the name, trimmed and ignoring case, against the display name or
//     the user name.
//
// Zero or several matches leave the task unassigned and flagged
// (Task.NeedsAssignment) with the sent name and e-mail, so an administrator
// assigns it by hand. A manual assignment sticks: the source's assignee is
// remembered (Task.AssignSource) and only a different one, reported later,
// is applied again. A flagged task whose assignee becomes uniquely matchable
// (a user was created or renamed meanwhile) is assigned by the next sync.

const maxAssignTextLen = 200

// dirUser is a user a task may be assigned to.
type dirUser struct {
	id, name, username, email string   // email: the primary address
	extra                     []string // additional addresses
}

// hasEmail reports whether the user has any address (primary or additional).
func (u dirUser) hasEmail() bool { return u.email != "" || len(u.extra) > 0 }

// hasAddress reports whether addr (ignoring case) is one of the user's addresses.
func (u dirUser) hasAddress(addr string) bool {
	if u.email != "" && strings.EqualFold(u.email, addr) {
		return true
	}
	for _, e := range u.extra {
		if strings.EqualFold(e, addr) {
			return true
		}
	}
	return false
}

// userDir is the set of users automatic assignment chooses from (enabled
// persons).
type userDir struct{ users []dirUser }

// dirCache holds the user directory of one reconciliation.
type dirCache struct{ d *userDir }

func loadUserDir(ctx context.Context, q queryer) (*userDir, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, display_name, username, COALESCE(email, '') FROM users WHERE kind = 'person' AND disabled = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	d := &userDir{}
	for rows.Next() {
		var u dirUser
		if err := rows.Scan(&u.id, &u.name, &u.username, &u.email); err != nil {
			rows.Close()
			return nil, err
		}
		u.name = strings.TrimSpace(u.name)
		d.users = append(d.users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	extra, err := q.QueryContext(ctx, `SELECT user_id, email FROM user_emails ORDER BY user_id, email`)
	if err != nil {
		return nil, err
	}
	defer extra.Close()
	byID := map[string]*dirUser{}
	for i := range d.users {
		byID[d.users[i].id] = &d.users[i]
	}
	for extra.Next() {
		var id, e string
		if err := extra.Scan(&id, &e); err != nil {
			return nil, err
		}
		if u := byID[id]; u != nil {
			u.extra = append(u.extra, e)
		}
	}
	return d, extra.Err()
}

// match returns the id of the one user the e-mail or name denotes ("" when
// there is none or several).
func (d *userDir) match(email, name string) string {
	if email != "" {
		// The users' own addresses (primary or additional) first; the username
		// only for accounts without any address (a username that looks like
		// someone else's address never beats that person's stored address).
		for _, byEmail := range []bool{true, false} {
			var found []string
			for _, u := range d.users {
				if byEmail && u.hasAddress(email) ||
					!byEmail && !u.hasEmail() && strings.EqualFold(u.username, email) {
					found = append(found, u.id)
				}
			}
			switch len(found) {
			case 1:
				return found[0]
			case 0:
			default:
				return ""
			}
		}
	}
	if name == "" {
		return ""
	}
	var found []string
	for _, u := range d.users {
		if strings.EqualFold(u.name, name) || strings.EqualFold(u.username, name) {
			found = append(found, u.id)
		}
	}
	if len(found) == 1 {
		return found[0]
	}
	return ""
}

// sourceAssignee returns the trimmed, limited name and e-mail an item
// reports and the key identifying them ("" when it reports none).
func sourceAssignee(it provider.TaskItem) (name, email, key string) {
	if it.Assignee == nil {
		return "", "", ""
	}
	name = cutRunes(strings.TrimSpace(it.Assignee.Name), maxAssignTextLen)
	email = cutRunes(strings.TrimSpace(it.Assignee.Email), maxAssignTextLen)
	if name == "" && email == "" {
		return "", "", ""
	}
	return name, email, strings.ToLower(email) + "|" + strings.ToLower(name)
}

// assignment is the assignment columns a mirrored item gets.
type assignment struct {
	assignee, name, email, source string
	needs                         bool
}

// directory returns the users to match against, loaded once per
// reconciliation.
func (o mirrorOpts) directory(ctx context.Context, q queryer) (*userDir, error) {
	if o.dir != nil && o.dir.d != nil {
		return o.dir.d, nil
	}
	d, err := loadUserDir(ctx, q)
	if err != nil {
		return nil, err
	}
	if o.dir != nil {
		o.dir.d = d
	}
	return d, nil
}

// newAssignment is the assignment of an item mirrored for the first time:
// the user the task was created for (local choice) wins over the match.
func newAssignment(ctx context.Context, tx *sql.Tx, it provider.TaskItem, o mirrorOpts) (assignment, error) {
	name, email, key := sourceAssignee(it)
	if key == "" {
		return assignment{assignee: o.assignee}, nil
	}
	a := assignment{name: name, email: email, source: key, assignee: o.assignee}
	if o.assignee != "" {
		return a, nil
	}
	dir, err := o.directory(ctx, tx)
	if err != nil {
		return a, err
	}
	a.assignee = dir.match(email, name)
	a.needs = a.assignee == ""
	return a, nil
}

// updateAssignment applies the source's assignee to the mirrored task ex; it
// reports whether the row changed.
func updateAssignment(ctx context.Context, tx *sql.Tx, ex *Task, it provider.TaskItem, now time.Time, o mirrorOpts) (bool, error) {
	name, email, key := sourceAssignee(it)
	var a assignment
	switch {
	case key == "":
		if ex.AssignSource == "" {
			return false, nil
		}
		// The source dropped its assignee: the local assignment stays, the
		// flag and the sent values go.
		a = assignment{assignee: ex.AssigneeID}
	case key != ex.AssignSource || ex.NeedsAssignment:
		dir, err := o.directory(ctx, tx)
		if err != nil {
			return false, err
		}
		uid := dir.match(email, name)
		if key == ex.AssignSource && uid == "" {
			return false, nil // same assignee as before, still no match
		}
		a = assignment{assignee: uid, name: name, email: email, source: key, needs: uid == ""}
	default:
		return false, nil
	}
	if a.assignee == ex.AssigneeID && a.name == ex.AssignName && a.email == ex.AssignEmail &&
		a.source == ex.AssignSource && a.needs == ex.NeedsAssignment {
		return false, nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE tasks SET assignee_id = ?, assign_name = ?, assign_email = ?, assign_source = ?,
		needs_assignment = ?, updated_at = ? WHERE id = ?`,
		nullStr(a.assignee), a.name, a.email, a.source, b2i(a.needs), store.FormatTime(now), ex.ID)
	return err == nil, err
}
