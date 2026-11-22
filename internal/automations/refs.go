package automations

import (
	"context"
	"errors"

	"smarthome/internal/devices"
	"smarthome/internal/helpers"
	"smarthome/internal/identity"
)

// UserLookup is what the reference checks use of the identity service
// (*identity.Service).
type UserLookup interface {
	GetUser(ctx context.Context, id string) (identity.User, error)
}

type registryRefs struct {
	reg   *devices.Registry
	h     *helpers.Service
	users UserLookup
}

// NewRegistryRefs checks references against the device registry (capabilities,
// devices), the helpers service (modes, persons) and the identity service
// (whether an owner is an administrator).
func NewRegistryRefs(reg *devices.Registry, h *helpers.Service, users UserLookup) RefChecker {
	return registryRefs{reg, h, users}
}

// OwnerIsAdmin implements OwnerChecker; an unknown owner is no administrator.
func (r registryRefs) OwnerIsAdmin(ctx context.Context, userID string) (bool, error) {
	u, err := r.users.GetUser(ctx, userID)
	if errors.Is(err, identity.ErrNotFound) {
		return false, nil
	}
	return err == nil && u.IsAdmin && !u.Disabled, err
}

func (r registryRefs) Capability(ctx context.Context, id string) (CapInfo, bool, error) {
	c, err := r.reg.GetCapability(ctx, id)
	if errors.Is(err, devices.ErrNotFound) {
		return CapInfo{}, false, nil
	}
	if err != nil {
		return CapInfo{}, false, err
	}
	return CapInfo{SecurityRelevant: c.SecurityRelevant, RequirePIN: c.RequirePIN}, true, nil
}

func (r registryRefs) DeviceExists(ctx context.Context, id string) (bool, error) {
	_, err := r.reg.GetDevice(ctx, id)
	return found(err, devices.ErrNotFound)
}

func (r registryRefs) ModeExists(ctx context.Context, id string) (bool, error) {
	_, err := r.h.Mode(ctx, id)
	return found(err, helpers.ErrNotFound)
}

func (r registryRefs) PersonExists(ctx context.Context, id string) (bool, error) {
	_, err := r.h.Person(ctx, id)
	return found(err, helpers.ErrNotFound)
}

func found(err, notFound error) (bool, error) {
	if errors.Is(err, notFound) {
		return false, nil
	}
	return err == nil, err
}
