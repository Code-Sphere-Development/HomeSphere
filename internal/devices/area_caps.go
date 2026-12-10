package devices

import "context"

// CapabilitiesInArea returns the IDs of the capabilities of type t on the
// devices of a room (an area), sorted by ID: what an action that targets
// "all lights of a room" reaches. Groups (their members are the devices that
// count) and disabled devices and capabilities are left out; the caller
// checks the rights per capability.
func (r *Registry) CapabilitiesInArea(ctx context.Context, areaID string, t CapType) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT c.id FROM capabilities c JOIN devices d ON d.id = c.device_id
		WHERE d.area_id = ? AND c.type = ? AND d.is_group = 0 AND d.disabled = 0 AND c.disabled = 0
		ORDER BY c.id`, areaID, string(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
