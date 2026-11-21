package devices

import (
	"context"
	"fmt"

	"smarthome/internal/policy"
)

// SnapshotSource checks that the actor may see the camera capability capID
// (CapabilityLevel at least policy.LevelView, else ErrNotFound) and returns
// the plugin and the plugin's capability ID to ask for a still image.
// A visible capability that is no camera is ErrInvalid; one without a
// plugin source ErrUnavailable. Snapshots must be fetched only through it.
func (r *Registry) SnapshotSource(ctx context.Context, a policy.Actor, capID string) (pluginID, extCapID string, err error) {
	lv, err := r.CapabilityLevel(ctx, a, capID)
	if err != nil {
		return "", "", err
	}
	if lv < policy.LevelView {
		return "", "", ErrNotFound
	}
	return r.CameraSource(ctx, capID)
}

// CameraSource returns the plugin and the plugin's capability ID of the
// camera capability capID, without any rights check: callers that serve a
// person must check the level first (SnapshotSource does). A capability
// that is no camera is ErrInvalid; one without a plugin source ErrUnavailable.
func (r *Registry) CameraSource(ctx context.Context, capID string) (pluginID, extCapID string, err error) {
	t, err := r.loadTarget(ctx, capID)
	if err != nil {
		return "", "", err
	}
	if t.cap.Type != CapCamera {
		return "", "", fmt.Errorf("%w: capability is no camera", ErrInvalid)
	}
	if t.pluginID == "" {
		return "", "", ErrUnavailable
	}
	return t.pluginID, t.extCapID, nil
}

// PluginLevel returns the highest level the actor has on any capability
// the plugin provides (LevelNone without one). Plugin pages and actions
// that need "view" or "control" are checked against it.
func (r *Registry) PluginLevel(ctx context.Context, a policy.Actor, pluginID string) (policy.Level, error) {
	eval, err := r.engine.Evaluator(ctx, a)
	if err != nil {
		return policy.LevelNone, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT c.id, c.device_id, COALESCE(d.area_id, '')
		FROM capability_sources s JOIN capabilities c ON c.id = s.capability_id JOIN devices d ON d.id = c.device_id
		WHERE s.plugin_id = ? ORDER BY c.id`, pluginID)
	if err != nil {
		return policy.LevelNone, err
	}
	defer rows.Close()
	best := policy.LevelNone
	for rows.Next() {
		var ref policy.CapRef
		if err := rows.Scan(&ref.CapabilityID, &ref.DeviceID, &ref.AreaID); err != nil {
			return policy.LevelNone, err
		}
		best = max(best, eval(ref))
	}
	return best, rows.Err()
}
