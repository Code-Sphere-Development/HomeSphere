package automations

import (
	"context"
	"errors"

	"smarthome/internal/devices"
	"smarthome/internal/helpers"
)

type registryRefs struct {
	reg *devices.Registry
	h   *helpers.Service
}

// NewRegistryRefs checks references against the device registry (capabilities,
// devices) and the helpers service (modes, persons).
func NewRegistryRefs(reg *devices.Registry, h *helpers.Service) RefChecker {
	return registryRefs{reg, h}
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
