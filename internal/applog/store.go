package applog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// ErrInvalidCursor is returned for a cursor List did not hand out.
var ErrInvalidCursor = errors.New("applog: invalid cursor")

// Row is a stored entry.
type Row struct {
	ID       int64
	FirstTS  string
	LastTS   string
	Level    string
	Source   string
	PluginID string
	Message  string
	Attrs    json.RawMessage
	Count    int
}

// Filter selects entries. Empty fields match everything; Before is the
// cursor of a previous page; Limit is 1..200 (default 50).
type Filter struct {
	Level, Source, PluginID string
	Before                  string
	Limit                   int
}

// List returns the entries ordered by last_ts DESC, id DESC and the cursor
// of the next page ("" at the end).
func List(ctx context.Context, db *sql.DB, f Filter) ([]Row, string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultListMax
	}
	if limit > 200 {
		limit = 200
	}
	var where []string
	var args []any
	for _, c := range []struct{ col, val string }{{"level", f.Level}, {"source", f.Source}, {"plugin_id", f.PluginID}} {
		if c.val != "" {
			where = append(where, c.col+" = ?")
			args = append(args, c.val)
		}
	}
	if f.Before != "" {
		ts, idStr, ok := strings.Cut(f.Before, "|")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if !ok || err != nil || ts == "" {
			return nil, "", ErrInvalidCursor
		}
		where = append(where, "(last_ts < ? OR (last_ts = ? AND id < ?))")
		args = append(args, ts, ts, id)
	}
	q := `SELECT id, first_ts, last_ts, level, source, plugin_id, message, attrs, count FROM app_log`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY last_ts DESC, id DESC LIMIT ?"
	args = append(args, limit+1)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var r Row
		var attrs string
		if err := rows.Scan(&r.ID, &r.FirstTS, &r.LastTS, &r.Level, &r.Source, &r.PluginID, &r.Message, &attrs, &r.Count); err != nil {
			return nil, "", err
		}
		r.Attrs = json.RawMessage(attrs)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = last.LastTS + "|" + strconv.FormatInt(last.ID, 10)
	}
	return out, next, nil
}

// Clear deletes all entries and returns how many there were.
func Clear(ctx context.Context, db *sql.DB) (int64, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM app_log`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
