package policy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"smarthome/internal/identity"
)

// Validate checks a scope: every target has a known kind and, except for
// TargetAll, an ID; administration access excludes targets.
func (s TokenScope) Validate() error {
	if s.Admin && len(s.Targets) > 0 {
		return errors.New("policy: administration access cannot be limited to targets")
	}
	for _, t := range s.Targets {
		if !t.Kind.Valid() {
			return fmt.Errorf("policy: unknown scope target kind %q", t.Kind)
		}
		if t.Kind != TargetAll && t.ID == "" {
			return fmt.Errorf("policy: scope target %q needs an id", t.Kind)
		}
	}
	return nil
}

// ParseTokenScope decodes and validates a stored scope. Unknown fields are
// an error: a scope that cannot be understood must not be widened by
// ignoring parts of it.
func ParseTokenScope(raw []byte) (TokenScope, error) {
	var s TokenScope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return TokenScope{}, fmt.Errorf("policy: token scope: %w", err)
	}
	if err := s.Validate(); err != nil {
		return TokenScope{}, err
	}
	return s, nil
}

// IdentityTokens authenticates API tokens stored by the identity service
// (it implements the API's token authenticator).
type IdentityTokens struct{ svc *identity.Service }

// NewIdentityTokens wraps the identity service.
func NewIdentityTokens(svc *identity.Service) IdentityTokens { return IdentityTokens{svc: svc} }

// AuthenticateToken resolves a token to an ActorToken carrying the token's
// scope and its user's current subject (roles, admin flag). Invalid,
// expired and deleted tokens and tokens of disabled users yield an error
// wrapping identity.ErrTokenInvalid, as does a stored scope that cannot be
// parsed; other errors are failures to check.
func (t IdentityTokens) AuthenticateToken(ctx context.Context, token string) (Actor, error) {
	tok, u, err := t.svc.AuthenticateToken(ctx, token)
	if err != nil {
		return Actor{}, err
	}
	scope, err := ParseTokenScope(tok.Scope)
	if err != nil {
		return Actor{}, errors.Join(identity.ErrTokenInvalid, err)
	}
	return Actor{Kind: ActorToken, UserID: u.ID, TokenID: tok.ID, Scope: &scope,
		Subject: Subject{UserID: u.ID, RoleIDs: u.RoleIDs, IsAdmin: u.IsAdmin, Disabled: u.Disabled}}, nil
}
