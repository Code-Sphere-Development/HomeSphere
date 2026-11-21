package devices

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// Registry is the device registry. Construct it with NewRegistry.
type Registry struct {
	db     *store.DB
	bus    *events.Bus
	engine *policy.Engine
	grants *policy.Store

	hookMu      sync.Mutex
	mergeHooks  []MergeHook
	manualHooks []ManualCommandHook

	cmds atomic.Pointer[CommandConfig] // see ConfigureCommands
}

// NewRegistry creates the registry. bus may be nil.
func NewRegistry(db *store.DB, bus *events.Bus, engine *policy.Engine, grants *policy.Store) *Registry {
	return &Registry{db: db, bus: bus, engine: engine, grants: grants}
}

func (r *Registry) changed(what string) {
	if r.bus != nil {
		r.bus.Publish(events.Event{Kind: events.KindDeviceChanged, Payload: what})
	}
}

func ts(t time.Time) string { return store.FormatTime(t) }

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CreateArea adds an area at the end of the current order.
func (r *Registry) CreateArea(ctx context.Context, name string) (Area, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Area{}, ErrInvalid
	}
	a := Area{ID: ids.New(), Name: name}
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(position)+1, 0) FROM areas`).Scan(&a.Position)
	if err != nil {
		return Area{}, err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO areas (id,name,position,created_at) VALUES (?,?,?,?)`,
		a.ID, a.Name, a.Position, ts(time.Now()))
	if err != nil {
		return Area{}, err
	}
	r.changed("area:" + a.ID)
	return a, nil
}

// UpdateArea changes name and/or position of an area.
func (r *Registry) UpdateArea(ctx context.Context, id string, p AreaPatch) error {
	if p.Name != nil && strings.TrimSpace(*p.Name) == "" {
		return ErrInvalid
	}
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		if p.Name != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE areas SET name=? WHERE id=?`, strings.TrimSpace(*p.Name), id); err != nil {
				return err
			}
		}
		if p.Position != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE areas SET position=? WHERE id=?`, *p.Position, id); err != nil {
				return err
			}
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM areas WHERE id=?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.changed("area:" + id)
	return nil
}

// DeleteArea removes an area. Its devices stay, without an area. Rights
// are preserved in the same transaction as if the devices had moved from
// the area to "no area" (policy.Store.PreserveOnMoveTx, as for merge and
// assign: area grants become capability grants, a subject shielded by an
// area grant keeps that shield, nobody gains access; losses are logged),
// then the grants on the area are deleted so they cannot dangle.
func (r *Registry) DeleteArea(ctx context.Context, id string) error {
	var grantsChanged int
	var reduced []policy.ReducedAccess
	err := r.db.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM areas WHERE id=?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		rows, err := tx.QueryContext(ctx, `SELECT c.id, c.device_id FROM capabilities c
			JOIN devices d ON d.id = c.device_id WHERE d.area_id = ? ORDER BY c.device_id, c.position, c.id`, id)
		if err != nil {
			return err
		}
		var moves []policy.CapMove
		for rows.Next() {
			var capID, devID string
			if err := rows.Scan(&capID, &devID); err != nil {
				rows.Close()
				return err
			}
			moves = append(moves, policy.CapMove{
				From: policy.CapRef{CapabilityID: capID, DeviceID: devID, AreaID: id},
				To:   policy.CapRef{CapabilityID: capID, DeviceID: devID},
			})
		}
		if err := closeRows(rows); err != nil {
			return err
		}
		added, red, err := r.grants.PreserveOnMoveTx(ctx, tx, moves, time.Now())
		if err != nil {
			return err
		}
		reduced = red
		if _, err := tx.ExecContext(ctx, `DELETE FROM areas WHERE id=?`, id); err != nil {
			return err
		}
		deleted, err := r.grants.DeleteByTargetTx(ctx, tx, policy.TargetArea, id)
		grantsChanged = added + deleted
		return err
	})
	if err != nil {
		return err
	}
	logReduced("area deletion", reduced)
	if grantsChanged > 0 {
		r.grants.NotifyChanged()
	}
	r.changed("area:" + id)
	return nil
}

// ListAreas returns all areas sorted by position, then name.
func (r *Registry) ListAreas(ctx context.Context) ([]Area, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,name,position FROM areas ORDER BY position, name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Area
	for rows.Next() {
		var a Area
		if err := rows.Scan(&a.ID, &a.Name, &a.Position); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func areaExists(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) error {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM areas WHERE id=?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return errors.Join(ErrInvalid, errors.New("unknown area"))
	}
	return nil
}
