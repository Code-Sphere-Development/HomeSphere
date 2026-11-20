package identity

import (
	"context"
	"database/sql"
	"errors"
)

// ErrSetupDone is returned by Setup once any user exists.
var ErrSetupDone = errors.New("identity: setup already done")

// SetupRequired reports whether no user exists yet (first start).
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return false, err
	}
	return n == 0, nil
}

// Setup creates the first administrator: a person with is_admin set,
// whatever nu says about kind and admin. It fails with ErrSetupDone if any
// user exists; the check and the insert are one transaction, so two
// concurrent setups cannot both succeed.
func (s *Service) Setup(ctx context.Context, nu NewUser) (User, error) {
	nu.Kind, nu.IsAdmin = KindPerson, true
	nu, hash, err := prepareUser(nu)
	if err != nil {
		return User{}, err
	}
	var id string
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrSetupDone
		}
		id, err = s.insertUser(ctx, tx, nu, hash)
		return err
	})
	if err != nil {
		return User{}, err
	}
	s.publish("user:" + id)
	return s.GetUser(ctx, id)
}
