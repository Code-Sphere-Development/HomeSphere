package api

import (
	"context"
	"net/http"
	"time"

	"smarthome/internal/sysinfo"
)

// SystemInfo is what the API uses of the system detection
// (*sysinfo.Collector).
type SystemInfo interface {
	Info(ctx context.Context) sysinfo.Info
}

// systemInfoUpdateAgent is the state of the host's update service.
type systemInfoUpdateAgent struct {
	Present   bool       `json:"present"`
	CheckedAt *time.Time `json:"checked_at"`
}

// systemInfoInstallation extends the detected installation by what the
// core knows from its own data. LastBackup and the sizes are omitted when
// unknown.
type systemInfoInstallation struct {
	sysinfo.Installation
	UpdateAgent    systemInfoUpdateAgent `json:"update_agent"`
	Plugins        int                   `json:"plugins"`
	PluginsEnabled int                   `json:"plugins_enabled"`
	Devices        int                   `json:"devices"`
	Capabilities   int                   `json:"capabilities"`
	DBBytes        *int64                `json:"db_bytes,omitempty"`
	DiskFreeBytes  *uint64               `json:"disk_free_bytes,omitempty"`
	DiskTotalBytes *uint64               `json:"disk_total_bytes,omitempty"`
	LastBackup     *time.Time            `json:"last_backup,omitempty"`
}

// systemInfoView is the answer of GET /admin/system/info.
type systemInfoView struct {
	Core         sysinfo.Core           `json:"core"`
	Environment  sysinfo.Environment    `json:"environment"`
	Installation systemInfoInstallation `json:"installation"`
}

// adminGetSystemInfo reports, read-only, what HomeSphere runs on. It
// contains no secrets (sysinfo reports only known SMARTHOME_* names).
func (s *server) adminGetSystemInfo(w http.ResponseWriter, r *http.Request) {
	info := s.deps.SysInfo.Info(r.Context())
	in := systemInfoInstallation{Installation: info.Installation}
	if s.deps.SelfUpdate != nil {
		st := s.systemUpdateStatus()
		in.UpdateAgent = systemInfoUpdateAgent{Present: s.deps.SelfUpdate.Agent(st), CheckedAt: st.CheckedAt}
	}
	if s.deps.Plugins != nil {
		for _, p := range s.deps.Plugins.List(r.Context()) {
			in.Plugins++
			if p.Enabled {
				in.PluginsEnabled++
			}
		}
	}
	if s.deps.Devices != nil {
		devs, err := s.deps.Devices.ListDevices(r.Context())
		if err != nil {
			internalError(w, r, err)
			return
		}
		for _, d := range devs {
			if d.IsGroup {
				continue
			}
			in.Devices++
			in.Capabilities += len(d.Capabilities)
		}
	}
	if s.deps.Health != nil {
		if res := s.deps.Health.Snapshot().Resources; res.DiskTotalBytes > 0 {
			in.DBBytes, in.DiskFreeBytes, in.DiskTotalBytes = &res.DBBytes, &res.DiskFreeBytes, &res.DiskTotalBytes
		}
	}
	if s.deps.Backup != nil {
		if infos, err := s.deps.Backup.List(); err == nil {
			for _, b := range infos {
				if in.LastBackup == nil || b.CreatedAt.After(*in.LastBackup) {
					t := b.CreatedAt
					in.LastBackup = &t
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, systemInfoView{Core: info.Core, Environment: info.Environment, Installation: in})
}
