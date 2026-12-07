package mobile

import (
	"context"
	"database/sql"
	"regexp"

	"smarthome/internal/store"
)

// Push registration: the app reports its APNs device token (internal/notify/apns
// sends to it). The token lives in the device row; it is not a secret towards
// the core but is never logged.

// APNs environments of a push token.
const (
	PushSandbox    = "sandbox"
	PushProduction = "production"
)

var pushTokenRe = regexp.MustCompile(`^[0-9a-fA-F]{64,200}$`)

// SetPush stores the device's APNs token (hex) and environment ("sandbox" or
// "production"). ErrInvalid for a malformed value, ErrNotFound if the device
// is gone.
func (s *Service) SetPush(ctx context.Context, id, token, environment string) error {
	if !pushTokenRe.MatchString(token) {
		return invalid("token must be 64 to 200 hex characters")
	}
	if environment != PushSandbox && environment != PushProduction {
		return invalid("environment must be sandbox or production")
	}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		// A token belongs to one device: a phone paired again as another
		// user must not keep notifying the old one.
		if _, err := tx.ExecContext(ctx, `UPDATE mobile_devices SET push_token = NULL, push_env = NULL, push_updated_at = NULL
			WHERE push_token = ? AND id <> ?`, token, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE mobile_devices SET push_token = ?, push_env = ?, push_updated_at = ? WHERE id = ?`,
			token, environment, store.FormatTime(s.now().UTC()), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	return err
}

// ClearPush removes the device's push token (ErrNotFound if the device is gone).
func (s *Service) ClearPush(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE mobile_devices SET push_token = NULL, push_env = NULL, push_updated_at = NULL WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
