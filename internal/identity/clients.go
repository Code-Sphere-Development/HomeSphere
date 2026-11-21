package identity

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Form factors a client can be fixed to (Client.FormFactorOverride).
const (
	FormFactorPhone   = "phone"
	FormFactorTablet  = "tablet"
	FormFactorDesktop = "desktop"
)

// ValidFormFactor reports whether f is a known form factor.
func ValidFormFactor(f string) bool {
	return f == FormFactorPhone || f == FormFactorTablet || f == FormFactorDesktop
}

// maxClientNameLen bounds client names (runes).
const maxClientNameLen = 100

// Client is an Endgerät: a browser or app a user signs in from. Its ID is
// kept in the sh_client cookie. FormFactorOverride is "" when the form
// factor is detected from the screen width; Theme is "" when the client
// inherits the user's colour scheme. A revoked client has no
// sessions and is never reused for a login.
type Client struct {
	ID, UserID, Name, UserAgent string
	FormFactorOverride          string
	Theme                       string
	Kiosk                       bool
	KioskIdleMinutes            int
	KioskDim                    KioskDim // zero = no dimming
	CreatedAt, LastSeenAt       time.Time
	Revoked                     bool
}

// ClientPatch changes a client; nil fields stay. FormFactorOverride ""
// removes the override, Theme "" the client's own colour scheme.
type ClientPatch struct {
	Name               *string
	FormFactorOverride *string
	Theme              *string
	Kiosk              *bool
	KioskIdleMinutes   *int
	KioskDim           *KioskDim // the zero value removes the dimming window
}

const clientCols = `id, user_id, name, user_agent, COALESCE(form_factor_override, ''), COALESCE(theme, ''), kiosk, kiosk_idle_minutes, COALESCE(kiosk_dim_from, ''), COALESCE(kiosk_dim_to, ''), created_at, last_seen_at, revoked`

func scanClient(r rowScanner) (Client, error) {
	var c Client
	var created, seen string
	var revoked, kiosk int
	if err := r.Scan(&c.ID, &c.UserID, &c.Name, &c.UserAgent, &c.FormFactorOverride, &c.Theme, &kiosk, &c.KioskIdleMinutes,
		&c.KioskDim.From, &c.KioskDim.To, &created, &seen, &revoked); err != nil {
		return Client{}, err
	}
	c.Kiosk = kiosk != 0
	c.CreatedAt, _ = store.ParseTime(created)
	c.LastSeenAt, _ = store.ParseTime(seen)
	c.Revoked = revoked != 0
	return c, nil
}

func cleanClientName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxClientNameLen {
		return "", ErrInvalidInput
	}
	return name, nil
}

// CreateClient registers a new client of the user.
func (s *Service) CreateClient(ctx context.Context, userID, name, userAgent string) (Client, error) {
	name, err := cleanClientName(name)
	if err != nil {
		return Client{}, err
	}
	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}
	now := store.FormatTime(s.now())
	id := ids.New()
	_, err = s.db.ExecContext(ctx, `INSERT INTO clients(id, user_id, name, user_agent, created_at, last_seen_at)
		VALUES (?,?,?,?,?,?)`, id, userID, name, userAgent, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
			return Client{}, ErrNotFound
		}
		return Client{}, err
	}
	return s.GetClient(ctx, id)
}

// GetClient returns a client.
func (s *Service) GetClient(ctx context.Context, id string) (Client, error) {
	c, err := scanClient(s.db.QueryRowContext(ctx, `SELECT `+clientCols+` FROM clients WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Client{}, ErrNotFound
	}
	return c, err
}

// ownClient returns the client id if it belongs to userID, else ErrNotFound.
func (s *Service) ownClient(ctx context.Context, q queryRower, userID, id string) (Client, error) {
	c, err := scanClient(q.QueryRowContext(ctx, `SELECT `+clientCols+` FROM clients WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Client{}, ErrNotFound
	}
	return c, err
}

type queryRower interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// ListClients returns the user's clients, revoked ones included, most
// recently seen first.
func (s *Service) ListClients(ctx context.Context, userID string) ([]Client, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+clientCols+` FROM clients WHERE user_id = ?
		ORDER BY last_seen_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Client{}
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateClient renames a client of the user or sets its form factor or
// colour scheme.
// Clients of other users are ErrNotFound; invalid values ErrInvalidInput.
func (s *Service) UpdateClient(ctx context.Context, userID, id string, p ClientPatch) error {
	var name string
	if p.Name != nil {
		var err error
		if name, err = cleanClientName(*p.Name); err != nil {
			return err
		}
	}
	if p.FormFactorOverride != nil && *p.FormFactorOverride != "" && !ValidFormFactor(*p.FormFactorOverride) {
		return ErrInvalidInput
	}
	if p.Theme != nil && *p.Theme != "" && !ValidTheme(*p.Theme) {
		return ErrInvalidInput
	}
	if p.KioskIdleMinutes != nil && (*p.KioskIdleMinutes < MinKioskIdleMinutes || *p.KioskIdleMinutes > MaxKioskIdleMinutes) {
		return ErrInvalidInput
	}
	if p.KioskDim != nil && !p.KioskDim.Valid() {
		return ErrInvalidInput
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.ownClient(ctx, tx, userID, id); err != nil {
			return err
		}
		if p.Name != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE clients SET name = ? WHERE id = ?`, name, id); err != nil {
				return err
			}
		}
		if p.FormFactorOverride != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE clients SET form_factor_override = NULLIF(?, '') WHERE id = ?`,
				*p.FormFactorOverride, id); err != nil {
				return err
			}
		}
		if p.Theme != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE clients SET theme = NULLIF(?, '') WHERE id = ?`, *p.Theme, id); err != nil {
				return err
			}
		}
		if p.Kiosk != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE clients SET kiosk = ? WHERE id = ?`, *p.Kiosk, id); err != nil {
				return err
			}
		}
		if p.KioskIdleMinutes != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE clients SET kiosk_idle_minutes = ? WHERE id = ?`, *p.KioskIdleMinutes, id); err != nil {
				return err
			}
		}
		if p.KioskDim != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE clients SET kiosk_dim_from = NULLIF(?, ''), kiosk_dim_to = NULLIF(?, '') WHERE id = ?`,
				p.KioskDim.From, p.KioskDim.To, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// RevokeClient marks a client of the user revoked, withdraws its trust and
// ends its sessions.
// Clients of other users are ErrNotFound.
func (s *Service) RevokeClient(ctx context.Context, userID, id string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.ownClient(ctx, tx, userID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE clients SET revoked = 1, trusted_at = NULL, trust_hash = NULL WHERE id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE client_id = ?`, id); err != nil {
			return err
		}
		// The client row stays (revoked), so the foreign key cascade of the
		// per-client navigation settings does not fire.
		if _, err := tx.ExecContext(ctx, `DELETE FROM nav_prefs WHERE client_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM start_prefs WHERE client_id = ?`, id)
		return err
	})
}

// CopyClientSettings copies the per-client settings (form factor override,
// colour scheme, kiosk mode, navigation and start dashboard) from one client of the user to another,
// replacing the target's. Name and identity stay.
func (s *Service) CopyClientSettings(ctx context.Context, userID, fromID, toID string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		from, err := s.ownClient(ctx, tx, userID, fromID)
		if err != nil {
			return err
		}
		if _, err := s.ownClient(ctx, tx, userID, toID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE clients SET form_factor_override = NULLIF(?, ''), theme = NULLIF(?, ''),
			kiosk = ?, kiosk_idle_minutes = ?, kiosk_dim_from = NULLIF(?, ''), kiosk_dim_to = NULLIF(?, '') WHERE id = ?`,
			from.FormFactorOverride, from.Theme, from.Kiosk, from.KioskIdleMinutes, from.KioskDim.From, from.KioskDim.To, toID); err != nil {
			return err
		}
		if fromID == toID {
			return nil
		}
		for _, st := range []struct {
			q    string
			args []any
		}{
			{`DELETE FROM nav_prefs WHERE client_id = ?`, []any{toID}},
			{`DELETE FROM start_prefs WHERE client_id = ?`, []any{toID}},
			{`INSERT INTO nav_prefs(user_id, client_id, dashboard_id, visible, position)
				SELECT user_id, ?, dashboard_id, visible, position FROM nav_prefs WHERE client_id = ?`, []any{toID, fromID}},
			{`INSERT INTO start_prefs(user_id, client_id, dashboard_id)
				SELECT user_id, ?, dashboard_id FROM start_prefs WHERE client_id = ?`, []any{toID, fromID}},
		} {
			if _, err := tx.ExecContext(ctx, st.q, st.args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// ClientForLogin returns the client a new session of the user runs on: the
// client named by the sh_client cookie if it belongs to the user and is not
// revoked, else a new client named after the user agent (in locale).
func (s *Service) ClientForLogin(ctx context.Context, userID, cookieClientID, userAgent, locale string) (Client, error) {
	if cookieClientID != "" {
		c, err := s.ownClient(ctx, s.db, userID, cookieClientID)
		if err == nil && !c.Revoked {
			return c, nil
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Client{}, err
		}
	}
	return s.CreateClient(ctx, userID, DescribeUserAgent(userAgent, locale), userAgent)
}

// DescribeUserAgent returns a short name for a client from its User-Agent,
// such as "Safari auf iPhone" (locale "de", the default) or "Safari on
// iPhone" ("en").
func DescribeUserAgent(ua, locale string) string {
	browser, platform := uaBrowser(ua), uaOS(ua)
	en := locale == "en"
	switch {
	case browser != "" && platform != "":
		if en {
			return browser + " on " + platform
		}
		return browser + " auf " + platform
	case browser != "":
		return browser
	case platform != "":
		return platform
	case en:
		return "Unknown device"
	default:
		return "Unbekanntes Endgerät"
	}
}

func uaBrowser(ua string) string {
	switch {
	case strings.Contains(ua, "Edg/") || strings.Contains(ua, "EdgiOS/") || strings.Contains(ua, "EdgA/"):
		return "Edge"
	case strings.Contains(ua, "OPR/"):
		return "Opera"
	case strings.Contains(ua, "Firefox/") || strings.Contains(ua, "FxiOS/"):
		return "Firefox"
	case strings.Contains(ua, "Chrome/") || strings.Contains(ua, "CriOS/"):
		return "Chrome"
	case strings.Contains(ua, "Safari/"):
		return "Safari"
	}
	return ""
}

func uaOS(ua string) string {
	switch {
	case strings.Contains(ua, "iPhone"):
		return "iPhone"
	case strings.Contains(ua, "iPad"):
		return "iPad"
	case strings.Contains(ua, "Android"):
		return "Android"
	case strings.Contains(ua, "Windows"):
		return "Windows"
	case strings.Contains(ua, "Macintosh"):
		return "Mac"
	case strings.Contains(ua, "Linux"):
		return "Linux"
	}
	return ""
}
