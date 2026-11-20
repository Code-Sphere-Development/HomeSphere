package devices

import (
	"context"
	"database/sql"
	"fmt"
)

// Helpers for the configuration import (internal/backup), which writes
// devices in a transaction of its own and must keep the registry's rules.
// After committing, the caller publishes the changes (KindDeviceChanged).

// ValidateCapability checks an imported capability against the rules of
// the registry: a known type, a display override (if any) compatible with
// the type, and security relevance for lock, alarm and camera. Errors wrap
// ErrInvalid.
func ValidateCapability(t CapType, displayOverride string, securityRelevant bool) error {
	if !KnownCapType(t) {
		return fmt.Errorf("%w: unknown capability type %q", ErrInvalid, t)
	}
	if displayOverride != "" && !DisplayCompatible(DisplayType(displayOverride), t) {
		return fmt.Errorf("%w: a %s cannot be shown as %q", ErrInvalid, t, displayOverride)
	}
	if DefaultSecurityRelevant(t) && !securityRelevant {
		return fmt.Errorf("%w: a %s is always security relevant", ErrInvalid, t)
	}
	return nil
}

// SetGroupMembersTx validates and replaces the members of a group
// capability like UpdateGroupMembers: at least one, no duplicates, only
// light, switch or group capabilities, no cycles (ErrGroupCycle).
func SetGroupMembersTx(ctx context.Context, tx *sql.Tx, groupCapID string, memberIDs []string) error {
	return setGroupMembersTx(ctx, tx, groupCapID, memberIDs)
}

// SyncGroupsTx recomputes the derived type and state of every group (call
// it after changing members or capabilities in tx).
func SyncGroupsTx(ctx context.Context, tx *sql.Tx) error {
	return syncGroupsTx(ctx, tx, newEffects())
}

// CheckGroupDisplayTx checks that a group capability's display override is
// compatible with its derived type (after SyncGroupsTx).
func CheckGroupDisplayTx(ctx context.Context, tx *sql.Tx, groupCapID, displayOverride string) error {
	return checkGroupDisplayTx(ctx, tx, groupCapID, displayOverride)
}
