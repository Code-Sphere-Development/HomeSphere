package devices

import "context"

// DeviceSource is a plugin device a core device is made of, with the
// identifiers the plugin reported for it (normalized, sorted).
type DeviceSource struct {
	PluginID    string
	ExternalID  string
	Identifiers []Identifier
}

// DeviceSources returns, per core device, the plugin devices behind it
// (administrator view; lets a plugin page find "its" core device).
func (r *Registry) DeviceSources(ctx context.Context) (map[string][]DeviceSource, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT pd.device_id, pd.plugin_id, pd.external_device_id,
			COALESCE(di.kind, ''), COALESCE(di.value, '')
		FROM plugin_devices pd
		LEFT JOIN device_identifiers di ON di.plugin_id = pd.plugin_id AND di.external_device_id = pd.external_device_id
		ORDER BY pd.device_id, pd.plugin_id, pd.external_device_id, di.kind, di.value`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]DeviceSource{}
	for rows.Next() {
		var devID, plugin, ext, kind, value string
		if err := rows.Scan(&devID, &plugin, &ext, &kind, &value); err != nil {
			return nil, err
		}
		list := out[devID]
		if n := len(list); n == 0 || list[n-1].PluginID != plugin || list[n-1].ExternalID != ext {
			list = append(list, DeviceSource{PluginID: plugin, ExternalID: ext, Identifiers: []Identifier{}})
		}
		if kind != "" {
			last := &list[len(list)-1]
			last.Identifiers = append(last.Identifiers, Identifier{Kind: kind, Value: value})
		}
		out[devID] = list
	}
	return out, rows.Err()
}
