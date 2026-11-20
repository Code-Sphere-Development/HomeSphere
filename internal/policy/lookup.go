package policy

import (
	"context"

	"smarthome/internal/identity"
)

// IdentityLookup adapts *identity.Service to UserLookup.
type IdentityLookup struct{ svc *identity.Service }

// NewIdentityLookup wraps the identity service.
func NewIdentityLookup(svc *identity.Service) IdentityLookup { return IdentityLookup{svc: svc} }

// GetSubject implements UserLookup.
func (l IdentityLookup) GetSubject(ctx context.Context, userID string) (Subject, error) {
	u, err := l.svc.GetUser(ctx, userID)
	if err != nil {
		return Subject{}, err
	}
	return Subject{UserID: u.ID, RoleIDs: u.RoleIDs, IsAdmin: u.IsAdmin, Disabled: u.Disabled}, nil
}
