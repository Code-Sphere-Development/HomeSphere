package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"smarthome/internal/audit"
	"smarthome/internal/identity"
	"smarthome/internal/paths"
	"smarthome/internal/store"
)

// Unlock lifts the account lock of username directly in the database
// below layout ("smarthome unlock"). It is the recovery path when no
// administrator can sign in – for example when the last administrator's
// account was locked by failed attempts – and needs access to the server's
// data directory. The other ways out are waiting for lockout_duration and
// POST /api/v1/admin/users/{id}/unlock by another administrator.
//
// It works while the server runs (SQLite WAL with busy timeout). It never
// creates a database and does not migrate one: the server does that. The
// unlock is audited as the system.
func Unlock(ctx context.Context, layout paths.Layout, username string) error {
	if _, err := os.Stat(layout.DB()); err != nil {
		return fmt.Errorf("unlock: database %s: %w", layout.DB(), err)
	}
	db, err := store.Open(layout.DB())
	if err != nil {
		return err
	}
	defer db.Close()
	ids := identity.NewService(db, nil)
	u, err := ids.GetUserByUsername(ctx, username)
	if errors.Is(err, identity.ErrNotFound) {
		return fmt.Errorf("unlock: no user %q", username)
	}
	if err != nil {
		return err
	}
	if err := ids.ResetFailures(ctx, u.ID); err != nil {
		return err
	}
	e := audit.AdminEntry(audit.Actor{Kind: "system", Name: "smarthome unlock"}, "user.unlock", "user", u.ID, u.DisplayName,
		map[string]any{"via": "cli"})
	return audit.New(db).Record(ctx, e)
}
