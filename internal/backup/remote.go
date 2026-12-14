package backup

import (
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/store"
)

// Remote target (cloud backup): every backup is encrypted (Encrypt, key
// from the installation's secret key) and uploaded to a WebDAV directory
// (Nextcloud, ownCloud, NAS); the same number of backups is kept there.
// Uploads run in the background after Create; a failure is a health
// warning until the next success.

// Remote kinds.
const (
	RemoteWebDAV = "webdav"
	RemoteS3     = "s3"
	// RemoteOneDrive uploads to the app folder of a Microsoft account
	// (Microsoft Graph, see onedrive.go).
	RemoteOneDrive = "onedrive"
)

const (
	remoteTimeout   = 30 * time.Minute // a whole upload
	remoteMetaLimit = 4 << 20          // PROPFIND answers
	maxRemoteError  = 500
)

// ErrRemoteNotConfigured: no remote target is set.
var ErrRemoteNotConfigured = errors.New("backup: no remote target")

// ErrRemoteInvalid: the remote configuration is not usable.
var ErrRemoteInvalid = errors.New("backup: invalid remote target")

// RemoteView is the remote target without its password.
type RemoteView struct {
	Kind        string `json:"kind"`
	URL         string `json:"url"`
	Region      string `json:"region"`
	Username    string `json:"username"`
	HasPassword bool   `json:"has_password"`
	// ClientID and Tenant configure OneDrive; Connected tells that a
	// refresh token (the result of the device login) is stored.
	ClientID  string     `json:"client_id"`
	Tenant    string     `json:"tenant"`
	Connected bool       `json:"connected"`
	Enabled   bool       `json:"enabled"`
	LastOKAt  *time.Time `json:"last_ok_at"`
	LastFile  string     `json:"last_file"`
	LastError string     `json:"last_error"`
}

// RemoteInput changes the remote target; Password nil keeps the stored one,
// "" removes it.
type RemoteInput struct {
	// Kind is "webdav" (default) or "s3"; for S3, URL is the bucket in
	// path style with an optional prefix, Username the access key,
	// Password the secret key and Region the signing region.
	Kind     string  `json:"kind"`
	Region   string  `json:"region"`
	URL      string  `json:"url"`
	Username string  `json:"username"`
	Password *string `json:"password"`
	Enabled  bool    `json:"enabled"`
	// ClientID and Tenant ("consumers" default, or "common") are for kind
	// "onedrive"; the login itself is a separate step.
	ClientID string `json:"client_id"`
	Tenant   string `json:"tenant"`
}

type remote struct {
	kind, url, region, username, password string
	// OneDrive: the app, the account type and the stored refresh token.
	clientID, tenant, refresh string
	enabled                   bool
}

// Remote returns the remote target (ErrRemoteNotConfigured if none).
func (s *Service) Remote(ctx context.Context) (RemoteView, error) {
	var v RemoteView
	var sealed, refresh string
	var ok sql.NullString
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT kind, url, region, username, password_sealed, client_id, tenant, refresh_token_sealed, enabled, last_ok_at, last_file, last_error
		FROM backup_remote WHERE id = 1`).Scan(&v.Kind, &v.URL, &v.Region, &v.Username, &sealed, &v.ClientID, &v.Tenant, &refresh, &v.Enabled, &ok, &v.LastFile, &v.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return RemoteView{}, ErrRemoteNotConfigured
	}
	if err != nil {
		return RemoteView{}, err
	}
	v.HasPassword = sealed != ""
	v.Connected = refresh != ""
	if ok.Valid {
		if t, err := store.ParseTime(ok.String); err == nil {
			v.LastOKAt = &t
		}
	}
	return v, nil
}

// checkRemoteURL accepts http(s) URLs with a host and without userinfo,
// query or fragment (credentials go in their own fields).
func checkRemoteURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: an http(s) URL of a WebDAV directory, without credentials or query", ErrRemoteInvalid)
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	return u.String(), nil
}

// origin is scheme and host of a checked URL, lower case.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// SetRemote stores the remote target (password sealed). Without a new
// password the server (scheme and host) and user must stay the same.
func (s *Service) SetRemote(ctx context.Context, in RemoteInput) (RemoteView, error) {
	if s.cfg.Box == nil {
		return RemoteView{}, fmt.Errorf("%w: no secret key", ErrRemoteInvalid)
	}
	if in.Kind == RemoteOneDrive {
		return s.setOneDrive(ctx, in)
	}
	u, err := checkRemoteURL(in.URL)
	if err != nil {
		return RemoteView{}, err
	}
	s.cancelOneDriveLogin()
	kind, region := in.Kind, strings.TrimSpace(in.Region)
	switch kind {
	case "", RemoteWebDAV:
		kind, region = RemoteWebDAV, ""
	case RemoteS3:
		if _, _, err := s3Parts(u); err != nil {
			return RemoteView{}, err
		}
		if region == "" {
			region = "us-east-1"
		}
		if !regionRE.MatchString(region) {
			return RemoteView{}, fmt.Errorf("%w: region", ErrRemoteInvalid)
		}
	default:
		return RemoteView{}, fmt.Errorf("%w: kind must be webdav, s3 or onedrive", ErrRemoteInvalid)
	}
	if utf8.RuneCountInString(in.Username) > 200 {
		return RemoteView{}, fmt.Errorf("%w: username too long", ErrRemoteInvalid)
	}
	user := strings.TrimSpace(in.Username)
	if in.Password == nil {
		// The stored password belongs to its server and account: it is not
		// sent to another origin or used for another user.
		var oldURL, oldUser, sealed string
		err := s.cfg.DB.QueryRowContext(ctx, `SELECT url, username, password_sealed FROM backup_remote WHERE id = 1`).Scan(&oldURL, &oldUser, &sealed)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return RemoteView{}, err
		}
		if sealed != "" && (origin(oldURL) != origin(u) || oldUser != user) {
			return RemoteView{}, fmt.Errorf("%w: re-enter the password when changing the server or user", ErrRemoteInvalid)
		}
		// Keep the stored password (none for a new target).
		_, err = s.cfg.DB.ExecContext(ctx, `INSERT INTO backup_remote(id, kind, url, region, username, enabled) VALUES (1, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET kind = excluded.kind, url = excluded.url, region = excluded.region,
				username = excluded.username, enabled = excluded.enabled,
				client_id = '', tenant = '', refresh_token_sealed = ''`,
			kind, u, region, user, in.Enabled)
	} else {
		sealed := ""
		if *in.Password != "" {
			if sealed, err = s.cfg.Box.Seal([]byte(*in.Password)); err != nil {
				return RemoteView{}, err
			}
		}
		_, err = s.cfg.DB.ExecContext(ctx, `INSERT INTO backup_remote(id, kind, url, region, username, password_sealed, enabled) VALUES (1, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET kind = excluded.kind, url = excluded.url, region = excluded.region,
				username = excluded.username, enabled = excluded.enabled, password_sealed = excluded.password_sealed,
				client_id = '', tenant = '', refresh_token_sealed = ''`,
			kind, u, region, user, sealed, in.Enabled)
	}
	if err != nil {
		return RemoteView{}, err
	}
	return s.Remote(ctx)
}

// DeleteRemote removes the remote target (uploaded backups stay there).
func (s *Service) DeleteRemote(ctx context.Context) error {
	s.cancelOneDriveLogin()
	_, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM backup_remote WHERE id = 1`)
	s.mu.Lock()
	s.remoteAt, s.remoteErr = time.Time{}, ""
	s.mu.Unlock()
	return err
}

func (s *Service) loadRemote(ctx context.Context) (remote, error) {
	var r remote
	var sealed, refresh string
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT kind, url, region, username, password_sealed, client_id, tenant, refresh_token_sealed, enabled FROM backup_remote WHERE id = 1`).
		Scan(&r.kind, &r.url, &r.region, &r.username, &sealed, &r.clientID, &r.tenant, &refresh, &r.enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return remote{}, ErrRemoteNotConfigured
	}
	if err != nil {
		return remote{}, err
	}
	if sealed != "" {
		if s.cfg.Box == nil {
			return remote{}, fmt.Errorf("%w: no secret key", ErrRemoteInvalid)
		}
		pw, err := s.cfg.Box.Open(sealed)
		if err != nil {
			return remote{}, fmt.Errorf("backup: remote password unreadable: %w", err)
		}
		r.password = string(pw)
	}
	if refresh != "" {
		if s.cfg.Box == nil {
			return remote{}, fmt.Errorf("%w: no secret key", ErrRemoteInvalid)
		}
		tok, err := s.cfg.Box.Open(refresh)
		if err != nil {
			return remote{}, fmt.Errorf("backup: OneDrive login unreadable: %w", err)
		}
		r.refresh = string(tok)
	}
	return r, nil
}

func (s *Service) remoteClient() *http.Client {
	if s.remoteHTTP != nil {
		return s.remoteHTTP
	}
	return &http.Client{Timeout: remoteTimeout, Transport: &http.Transport{TLSHandshakeTimeout: 15 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute, IdleConnTimeout: 30 * time.Second}}
}

func (r remote) request(ctx context.Context, method, rawURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	if r.username != "" || r.password != "" {
		req.SetBasicAuth(r.username, r.password)
	}
	req.Header.Set("User-Agent", "HomeSphere")
	return req, nil
}

func statusErr(method string, resp *http.Response) error {
	return fmt.Errorf("WebDAV %s: HTTP %d", method, resp.StatusCode)
}

// TestRemote checks the stored target: the directory must answer PROPFIND.
func (s *Service) TestRemote(ctx context.Context) error {
	r, err := s.loadRemote(ctx)
	if err != nil {
		return err
	}
	if r.kind == RemoteOneDrive {
		if err := s.odCheck(ctx, r); err != nil {
			return err
		}
	}
	_, err = s.listRemote(ctx, r)
	return err
}

// propfind is the part of a WebDAV multistatus answer used here.
type propfind struct {
	Responses []struct {
		Href string `xml:"href"`
	} `xml:"response"`
}

var regionRE = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

var remoteNameRE = regexp.MustCompile(`^smarthome-[0-9]{8}-[0-9]{6}\.db(\.gz)?` + regexp.QuoteMeta(EncryptedSuffix) + `$`)

// listRemote returns the names of our encrypted backups at the target, sorted.
func (s *Service) listRemote(ctx context.Context, r remote) ([]string, error) {
	switch r.kind {
	case RemoteS3:
		return s.s3List(ctx, r)
	case RemoteOneDrive:
		return s.odList(ctx, r)
	}
	return s.davList(ctx, r)
}

// davList lists a WebDAV directory.
func (s *Service) davList(ctx context.Context, r remote) ([]string, error) {
	req, err := r.request(ctx, "PROPFIND", r.url, strings.NewReader(`<?xml version="1.0"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/></d:prop></d:propfind>`))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml")
	resp, err := s.remoteClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, statusErr("PROPFIND", resp)
	}
	var m propfind
	if err := xml.NewDecoder(io.LimitReader(resp.Body, remoteMetaLimit)).Decode(&m); err != nil {
		return nil, fmt.Errorf("WebDAV PROPFIND: unreadable answer: %w", err)
	}
	var out []string
	for _, x := range m.Responses {
		p, err := url.PathUnescape(strings.TrimSuffix(x.Href, "/"))
		if err != nil {
			continue
		}
		if name := path.Base(p); remoteNameRE.MatchString(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// uploadRemote encrypts the backup at file and uploads it, then keeps the
// newest keep backups there. The outcome is recorded (health, last_*).
func (s *Service) uploadRemote(ctx context.Context, file string, keep int) {
	r, err := s.loadRemote(ctx)
	if errors.Is(err, ErrRemoteNotConfigured) || (err == nil && !r.enabled) {
		return
	}
	name := path.Base(file) + EncryptedSuffix
	if err == nil {
		err = s.putRemote(ctx, r, file, name)
	}
	if err == nil {
		err = s.pruneRemote(ctx, r, keep)
	}
	s.recordRemote(ctx, name, err)
}

func (s *Service) putRemote(ctx context.Context, r remote, file, name string) error {
	if s.cfg.SecretKey == nil {
		return fmt.Errorf("%w: no secret key", ErrRemoteInvalid)
	}
	key, err := s.cfg.SecretKey()
	if err != nil {
		return fmt.Errorf("backup: secret key: %w", err)
	}
	switch r.kind {
	case RemoteS3:
		return s.s3Put(ctx, r, file, name, key)
	case RemoteOneDrive:
		return s.odPut(ctx, r, file, name, key)
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(Encrypt(pw, f, key)) }()
	defer pr.Close()
	req, err := r.request(ctx, http.MethodPut, r.url+url.PathEscape(name), pr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := s.remoteClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return statusErr("PUT", resp)
	}
	return nil
}

func (s *Service) pruneRemote(ctx context.Context, r remote, keep int) error {
	names, err := s.listRemote(ctx, r)
	if err != nil {
		return err
	}
	for len(names) > keep {
		if r.kind == RemoteS3 || r.kind == RemoteOneDrive {
			del := s.s3Delete
			if r.kind == RemoteOneDrive {
				del = s.odDelete
			}
			if err := del(ctx, r, names[0]); err != nil {
				return err
			}
			names = names[1:]
			continue
		}
		req, err := r.request(ctx, http.MethodDelete, r.url+url.PathEscape(names[0]), nil)
		if err != nil {
			return err
		}
		resp, err := s.remoteClient().Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
			return statusErr("DELETE", resp)
		}
		names = names[1:]
	}
	return nil
}

func (s *Service) recordRemote(ctx context.Context, name string, err error) {
	now := s.cfg.Now()
	s.mu.Lock()
	if err == nil {
		s.remoteAt, s.remoteErr = time.Time{}, ""
	} else {
		if s.remoteAt.IsZero() {
			s.remoteAt = now
		}
		s.remoteErr = truncateUTF8(err.Error(), maxRemoteError)
	}
	msg := s.remoteErr
	s.mu.Unlock()
	if err != nil {
		slog.Error("backup: upload to remote target failed", "err", err)
		_, _ = s.cfg.DB.ExecContext(ctx, `UPDATE backup_remote SET last_error = ? WHERE id = 1`, msg)
		return
	}
	slog.Info("backup: uploaded to remote target", "name", name)
	_, _ = s.cfg.DB.ExecContext(ctx, `UPDATE backup_remote SET last_ok_at = ?, last_file = ?, last_error = '' WHERE id = 1`,
		store.FormatTime(now), name)
}

func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
