package apps

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"smarthome/internal/supervisor"
)

// Reconcile aligns the installed-app records with what the supervisor
// reports: an installed app without a record gets one (kind installed, the
// next free port, frame mode, an empty access list so admins only), and a
// changed host port updates the upstream address. Records are never
// deleted here: an app missing from installed (or an unreachable
// supervisor, which passes nothing) proves nothing; only a successful
// remove job deletes (DeleteInstalled). It reports whether a record
// changed. Errors of single apps do not stop the others.
func (s *Store) Reconcile(ctx context.Context, installed []supervisor.Installed, catalog []supervisor.CatalogEntry) (changed bool, err error) {
	list, err := s.List(ctx)
	if err != nil {
		return false, err
	}
	byCatalog := map[string]App{}
	for _, a := range list {
		if a.Kind == KindInstalled {
			byCatalog[a.CatalogID] = a
		}
	}
	entries := map[string]supervisor.CatalogEntry{}
	for _, e := range catalog {
		entries[e.ID] = e
	}
	var errs []error
	for _, in := range installed {
		if in.HostPort <= 0 {
			continue
		}
		upstream := "http://127.0.0.1:" + strconv.Itoa(in.HostPort)
		if a, ok := byCatalog[in.CatalogID]; ok {
			if a.UpstreamURL == upstream {
				continue
			}
			if _, err := s.Update(ctx, a.ID, Patch{UpstreamURL: &upstream}); err != nil {
				errs = append(errs, fmt.Errorf("apps: reconcile %s: %w", in.CatalogID, err))
				continue
			}
			changed = true
			continue
		}
		// A market app brings its name and icon in installed itself.
		n := NewApp{Name: in.Name, Icon: in.Icon, Kind: KindInstalled, CatalogID: in.CatalogID, UpstreamURL: upstream, OpenMode: OpenFrame}
		if e, ok := entries[in.CatalogID]; ok {
			n.Name, n.Icon = e.Name, e.Icon
		}
		// Whatever the supervisor reports must not keep the record from
		// being created.
		if !validText(n.Icon, maxIconLen) {
			n.Icon = ""
		}
		if n.Name == "" || !validText(n.Name, maxNameLen) {
			n.Name = in.CatalogID
		}
		if _, err := s.Create(ctx, n); err != nil {
			if errors.Is(err, ErrConflict) {
				// A concurrent run created the record, or the port range is full.
				err = fmt.Errorf("%w (catalog entry taken or no free port)", err)
			}
			errs = append(errs, fmt.Errorf("apps: reconcile %s: %w", in.CatalogID, err))
			continue
		}
		changed = true
	}
	return changed, errors.Join(errs...)
}

// HasInstalled reports whether any installed app has a record; the
// availability checker only probes the supervisor then.
func (s *Store) HasInstalled(ctx context.Context) bool {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM apps WHERE kind = ?`, KindInstalled).Scan(&n); err != nil {
		return false
	}
	return n > 0
}
