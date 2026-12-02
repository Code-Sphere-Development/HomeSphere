package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OneDrive remote target (Microsoft Graph). Authorization is OAuth 2.0
// device code flow against a public client the admin registered in
// Microsoft Entra (no redirect URI, so it works on a headless server) with
// the scope Files.ReadWrite.AppFolder: HomeSphere only sees its own app
// folder. Files go to /me/drive/special/approot:/HomeSphere/<name> via an
// upload session (chunked, resumable). The refresh token is stored sealed
// (like a password) and never logged.

const (
	msLoginBase = "https://login.microsoftonline.com"
	msGraphBase = "https://graph.microsoft.com/v1.0"
	odScope     = "offline_access Files.ReadWrite.AppFolder"
	odFolder    = "HomeSphere"

	// Upload fragments must be multiples of 320 KiB and at most 60 MiB.
	odChunkUnit    = 320 << 10
	odChunkDefault = 32 * odChunkUnit // 10 MiB
	odTries        = 5                // per fragment
)

var (
	clientIDRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

	// ErrOneDriveLoginExpired: the refresh token is no longer accepted;
	// the device login has to be repeated.
	ErrOneDriveLoginExpired = errors.New("OneDrive: login expired or revoked, sign in with Microsoft again")
)

// DeviceLogin is what the admin needs to approve the device login.
type DeviceLogin struct {
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// DeviceLoginStatus is the state of the running (or last) device login.
type DeviceLoginStatus struct {
	// Status is "none", "pending", "done" or "error".
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type oneDriveState struct {
	// Test hooks: empty/zero means the real endpoints and timings.
	loginBase, graphBase string
	poll                 time.Duration // replaces the server's interval
	backoff              time.Duration // wait between upload retries
	chunk                int

	mu     sync.Mutex
	login  DeviceLoginStatus
	cancel context.CancelFunc
	// Cached access token (valid for the refresh token it came from).
	access    string
	accessFor string
	accessEnd time.Time
}

func (s *Service) odLoginBase() string {
	if s.od.loginBase != "" {
		return s.od.loginBase
	}
	return msLoginBase
}

func (s *Service) odGraphBase() string {
	if s.od.graphBase != "" {
		return s.od.graphBase
	}
	return msGraphBase
}

func (s *Service) odChunk() int {
	if s.od.chunk > 0 {
		return s.od.chunk
	}
	return odChunkDefault
}

// setOneDrive stores the OneDrive configuration. A changed app or account
// type invalidates the stored login.
func (s *Service) setOneDrive(ctx context.Context, in RemoteInput) (RemoteView, error) {
	id := strings.TrimSpace(in.ClientID)
	if !clientIDRE.MatchString(id) {
		return RemoteView{}, fmt.Errorf("%w: the client ID is a GUID (Application (client) ID of the Entra app)", ErrRemoteInvalid)
	}
	tenant := strings.TrimSpace(in.Tenant)
	switch tenant {
	case "":
		tenant = "consumers"
	case "consumers", "common":
	default:
		return RemoteView{}, fmt.Errorf("%w: tenant must be consumers or common", ErrRemoteInvalid)
	}
	var oldKind, oldID, oldTenant string
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT kind, client_id, tenant FROM backup_remote WHERE id = 1`).Scan(&oldKind, &oldID, &oldTenant)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RemoteView{}, err
	}
	s.cancelOneDriveLogin()
	keep := oldKind == RemoteOneDrive && strings.EqualFold(oldID, id) && oldTenant == tenant
	_, err = s.cfg.DB.ExecContext(ctx, `INSERT INTO backup_remote(id, kind, url, client_id, tenant, enabled) VALUES (1, 'onedrive', '', ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET kind = 'onedrive', url = '', region = '', username = '', password_sealed = '',
			client_id = excluded.client_id, tenant = excluded.tenant, enabled = excluded.enabled,
			refresh_token_sealed = CASE WHEN ? THEN refresh_token_sealed ELSE '' END`,
		id, tenant, in.Enabled, keep)
	if err != nil {
		return RemoteView{}, err
	}
	return s.Remote(ctx)
}

// cancelOneDriveLogin stops a running device login and forgets the cached
// access token.
func (s *Service) cancelOneDriveLogin() {
	s.od.mu.Lock()
	defer s.od.mu.Unlock()
	if s.od.cancel != nil {
		s.od.cancel()
		s.od.cancel = nil
	}
	s.od.login = DeviceLoginStatus{}
	s.od.access, s.od.accessFor = "", ""
}

// OneDriveLoginStatus reports the device login.
func (s *Service) OneDriveLoginStatus() DeviceLoginStatus {
	s.od.mu.Lock()
	defer s.od.mu.Unlock()
	if s.od.login.Status == "" {
		return DeviceLoginStatus{Status: "none"}
	}
	return s.od.login
}

// tokenResponse is the part of the identity platform's answers used here.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

// odForm posts a form to the identity platform and decodes the answer
// (also for 4xx, which carry the OAuth error).
func (s *Service) odForm(ctx context.Context, r remote, endpoint string, v url.Values, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.odLoginBase()+"/"+r.tenant+"/oauth2/v2.0/"+endpoint, strings.NewReader(v.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "HomeSphere")
	resp, err := s.remoteClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, remoteMetaLimit)).Decode(out); err != nil {
		return resp.StatusCode, fmt.Errorf("Microsoft identity: HTTP %d, unreadable answer", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

func oauthError(code, desc string) error {
	if desc != "" {
		if i := strings.IndexAny(desc, "\r\n"); i >= 0 {
			desc = desc[:i]
		}
		return fmt.Errorf("Microsoft identity: %s: %s", code, truncateUTF8(desc, 200))
	}
	return fmt.Errorf("Microsoft identity: %s", code)
}

// StartOneDriveLogin begins the device code flow for the stored OneDrive
// configuration and polls for the approval in the background; the outcome
// is OneDriveLoginStatus. A new start replaces a running login.
func (s *Service) StartOneDriveLogin(ctx context.Context) (DeviceLogin, error) {
	if s.cfg.Box == nil {
		return DeviceLogin{}, fmt.Errorf("%w: no secret key", ErrRemoteInvalid)
	}
	r, err := s.loadRemote(ctx)
	if err != nil {
		return DeviceLogin{}, err
	}
	if r.kind != RemoteOneDrive {
		return DeviceLogin{}, fmt.Errorf("%w: the target is not OneDrive", ErrRemoteInvalid)
	}
	var dc struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
		Error           string `json:"error"`
		Description     string `json:"error_description"`
	}
	status, err := s.odForm(ctx, r, "devicecode", url.Values{"client_id": {r.clientID}, "scope": {odScope}}, &dc)
	if err != nil {
		return DeviceLogin{}, err
	}
	if status != http.StatusOK || dc.DeviceCode == "" || dc.UserCode == "" {
		if dc.Error != "" {
			return DeviceLogin{}, oauthError(dc.Error, dc.Description)
		}
		return DeviceLogin{}, fmt.Errorf("Microsoft identity: HTTP %d", status)
	}
	if dc.ExpiresIn <= 0 || dc.ExpiresIn > 3600 {
		dc.ExpiresIn = 900
	}
	if dc.Interval <= 0 {
		dc.Interval = 5
	}
	pctx, cancel := context.WithTimeout(context.Background(), time.Duration(dc.ExpiresIn)*time.Second)
	s.od.mu.Lock()
	if s.od.cancel != nil {
		s.od.cancel()
	}
	s.od.cancel = cancel
	s.od.login = DeviceLoginStatus{Status: "pending"}
	s.od.mu.Unlock()
	go s.pollOneDriveLogin(pctx, r, dc.DeviceCode, time.Duration(dc.Interval)*time.Second)
	return DeviceLogin{UserCode: dc.UserCode, VerificationURI: dc.VerificationURI, ExpiresIn: dc.ExpiresIn, Interval: dc.Interval}, nil
}

func (s *Service) pollOneDriveLogin(ctx context.Context, r remote, deviceCode string, interval time.Duration) {
	finish := func(st DeviceLoginStatus) {
		s.od.mu.Lock()
		defer s.od.mu.Unlock()
		// A cancelled login (replaced, or the target changed) must not
		// overwrite the state of its successor.
		if ctx.Err() == nil || st.Status == "done" {
			s.od.login = st
		}
	}
	for {
		d := interval
		if s.od.poll > 0 {
			d = s.od.poll
		}
		if !s.wait(ctx, d) {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				s.od.mu.Lock()
				s.od.login = DeviceLoginStatus{Status: "error", Error: "the code expired, start the sign-in again"}
				s.od.mu.Unlock()
			}
			return
		}
		var tr tokenResponse
		_, err := s.odForm(ctx, r, "token", url.Values{
			"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "client_id": {r.clientID}, "device_code": {deviceCode}}, &tr)
		if err != nil {
			// A network hiccup is retried until the code expires.
			if ctx.Err() == nil {
				slog.Warn("backup: OneDrive login poll failed", "err", err)
			}
			continue
		}
		switch tr.Error {
		case "":
			if tr.RefreshToken == "" {
				finish(DeviceLoginStatus{Status: "error", Error: "Microsoft sent no refresh token (scope offline_access missing?)"})
				return
			}
			if err := s.storeRefreshToken(ctx, r, tr.RefreshToken); err != nil {
				finish(DeviceLoginStatus{Status: "error", Error: err.Error()})
				return
			}
			s.od.mu.Lock()
			s.od.access, s.od.accessFor = "", ""
			s.od.mu.Unlock()
			slog.Info("backup: OneDrive login completed")
			finish(DeviceLoginStatus{Status: "done"})
			return
		case "authorization_pending":
		case "slow_down":
			interval += 5 * time.Second
		case "authorization_declined":
			finish(DeviceLoginStatus{Status: "error", Error: "the sign-in was declined"})
			return
		case "expired_token", "bad_verification_code":
			finish(DeviceLoginStatus{Status: "error", Error: "the code expired, start the sign-in again"})
			return
		default:
			finish(DeviceLoginStatus{Status: "error", Error: oauthError(tr.Error, tr.Description).Error()})
			return
		}
	}
}

// storeRefreshToken seals the token into the row it was requested for (the
// target may have changed meanwhile).
func (s *Service) storeRefreshToken(ctx context.Context, r remote, token string) error {
	sealed, err := s.cfg.Box.Seal([]byte(token))
	if err != nil {
		return err
	}
	res, err := s.cfg.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE backup_remote SET refresh_token_sealed = ?, last_error = ''
		WHERE id = 1 AND kind = 'onedrive' AND client_id = ? AND tenant = ?`, sealed, r.clientID, r.tenant)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("the OneDrive target was changed during the sign-in")
	}
	return nil
}

// odToken returns a valid access token, refreshing it with the stored
// refresh token (which Microsoft may rotate; the new one is stored).
func (s *Service) odToken(ctx context.Context, r remote, force bool) (string, error) {
	if r.refresh == "" {
		return "", errors.New("OneDrive: not signed in, use \"Sign in with Microsoft\"")
	}
	app := r.clientID + "/" + r.tenant
	s.od.mu.Lock()
	if !force && s.od.access != "" && s.od.accessFor == app && s.cfg.Now().Before(s.od.accessEnd) {
		tok := s.od.access
		s.od.mu.Unlock()
		return tok, nil
	}
	s.od.mu.Unlock()
	// The stored token is the newest (an earlier call may have rotated it).
	if cur, err := s.loadRemote(ctx); err == nil && cur.clientID == r.clientID && cur.tenant == r.tenant && cur.refresh != "" {
		r.refresh = cur.refresh
	}
	var tr tokenResponse
	status, err := s.odForm(ctx, r, "token", url.Values{
		"grant_type": {"refresh_token"}, "client_id": {r.clientID}, "refresh_token": {r.refresh}, "scope": {odScope}}, &tr)
	if err != nil {
		return "", err
	}
	if tr.Error == "invalid_grant" || tr.Error == "interaction_required" {
		return "", ErrOneDriveLoginExpired
	}
	if tr.Error != "" {
		return "", oauthError(tr.Error, tr.Description)
	}
	if status != http.StatusOK || tr.AccessToken == "" {
		return "", fmt.Errorf("Microsoft identity: HTTP %d", status)
	}
	if tr.RefreshToken != "" && tr.RefreshToken != r.refresh {
		if err := s.storeRefreshToken(ctx, r, tr.RefreshToken); err != nil {
			return "", err
		}
	}
	if tr.ExpiresIn <= 0 {
		tr.ExpiresIn = 600
	}
	s.od.mu.Lock()
	s.od.access, s.od.accessFor = tr.AccessToken, app
	s.od.accessEnd = s.cfg.Now().Add(time.Duration(tr.ExpiresIn)*time.Second - time.Minute)
	s.od.mu.Unlock()
	return tr.AccessToken, nil
}

// odGraph calls Graph with the access token; a 401 refreshes it once.
// mkBody builds the body anew for each try (nil for none).
func (s *Service) odGraph(ctx context.Context, r remote, method, rawURL string, mkBody func() io.Reader, hdr map[string]string) (*http.Response, error) {
	for try := 0; ; try++ {
		tok, err := s.odToken(ctx, r, try > 0)
		if err != nil {
			return nil, err
		}
		var body io.Reader
		if mkBody != nil {
			body = mkBody()
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", "HomeSphere")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := s.remoteClient().Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusUnauthorized && try == 0 {
			resp.Body.Close()
			continue
		}
		return resp, nil
	}
}

// stripURL removes the request URL from a transport error: the upload URL
// is pre-authenticated, so its query carries a secret that must not reach
// logs or the recorded last_error.
func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

// odNextLink checks a Graph paging link before it is followed (with the
// access token): https and exactly the Graph host.
func (s *Service) odNextLink(link string) error {
	u, err := url.Parse(link)
	base, berr := url.Parse(s.odGraphBase())
	if err != nil || berr != nil || u.Host == "" || u.Host != base.Host || u.Scheme != base.Scheme || (u.Scheme != "https" && s.od.graphBase == "") {
		return errors.New("OneDrive list: refusing a paging link to another server")
	}
	return nil
}

func graphErr(op string, resp *http.Response) error {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, remoteMetaLimit)).Decode(&e)
	if e.Error.Code != "" {
		return fmt.Errorf("OneDrive %s: HTTP %d (%s)", op, resp.StatusCode, truncateUTF8(e.Error.Code, 100))
	}
	return fmt.Errorf("OneDrive %s: HTTP %d", op, resp.StatusCode)
}

func (s *Service) odItemURL(name string) string {
	return s.odGraphBase() + "/me/drive/special/approot:/" + odFolder + "/" + url.PathEscape(name)
}

// odCheck verifies the login and the access to the app folder.
func (s *Service) odCheck(ctx context.Context, r remote) error {
	resp, err := s.odGraph(ctx, r, http.MethodGet, s.odGraphBase()+"/me/drive/special/approot?$select=id", nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return graphErr("app folder", resp)
	}
	return nil
}

// odList returns the names of our encrypted backups in the app folder, sorted.
func (s *Service) odList(ctx context.Context, r remote) ([]string, error) {
	next := s.odGraphBase() + "/me/drive/special/approot:/" + odFolder + ":/children?$select=name&$top=200"
	var out []string
	for pages := 0; next != "" && pages < 100; pages++ {
		resp, err := s.odGraph(ctx, r, http.MethodGet, next, nil, nil)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusNotFound { // no folder yet: no backups
			resp.Body.Close()
			return nil, nil
		}
		if resp.StatusCode != http.StatusOK {
			defer resp.Body.Close()
			return nil, graphErr("list", resp)
		}
		var page struct {
			Value []struct {
				Name string `json:"name"`
			} `json:"value"`
			Next string `json:"@odata.nextLink"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, remoteMetaLimit)).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("OneDrive list: unreadable answer: %w", err)
		}
		for _, v := range page.Value {
			if remoteNameRE.MatchString(v.Name) {
				out = append(out, v.Name)
			}
		}
		next = page.Next
		if next != "" {
			if err := s.odNextLink(next); err != nil {
				return nil, err
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *Service) odDelete(ctx context.Context, r remote, name string) error {
	resp, err := s.odGraph(ctx, r, http.MethodDelete, s.odItemURL(name), nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return graphErr("delete", resp)
	}
	return nil
}

// odNextOffset asks the upload session which byte it expects next.
func (s *Service) odNextOffset(ctx context.Context, uploadURL string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uploadURL, nil)
	if err != nil {
		return 0, stripURL(err)
	}
	req.Header.Set("User-Agent", "HomeSphere")
	resp, err := s.remoteClient().Do(req)
	if err != nil {
		return 0, stripURL(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("OneDrive upload session: HTTP %d", resp.StatusCode)
	}
	var st struct {
		Ranges []string `json:"nextExpectedRanges"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, remoteMetaLimit)).Decode(&st); err != nil || len(st.Ranges) == 0 {
		return 0, errors.New("OneDrive upload session: no next expected range")
	}
	from, _, _ := strings.Cut(st.Ranges[0], "-")
	return strconv.ParseInt(from, 10, 64)
}

// odPut encrypts the backup and uploads it through an upload session. The
// source is streamed, so a failed fragment is resent from memory: the
// session's nextExpectedRanges decides from where (within the fragment).
func (s *Service) odPut(ctx context.Context, r remote, file, name string, key []byte) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	total := encryptedSize(fi.Size())
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(Encrypt(pw, f, key)) }()
	defer pr.Close()

	resp, err := s.odGraph(ctx, r, http.MethodPost, s.odItemURL(name)+":/createUploadSession",
		func() io.Reader { return strings.NewReader(`{"item":{"@microsoft.graph.conflictBehavior":"replace"}}`) },
		map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return graphErr("upload session", resp)
	}
	var sess struct {
		UploadURL string `json:"uploadUrl"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, remoteMetaLimit)).Decode(&sess)
	resp.Body.Close()
	if err != nil || sess.UploadURL == "" {
		return errors.New("OneDrive upload session: unreadable answer")
	}
	err = s.odSend(ctx, sess.UploadURL, pr, total)
	if err != nil {
		// Free the session (best effort).
		if req, e := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodDelete, sess.UploadURL, nil); e == nil {
			if resp, e := s.remoteClient().Do(req); e == nil {
				resp.Body.Close()
			}
		}
	}
	return err
}

func (s *Service) odSend(ctx context.Context, uploadURL string, src io.Reader, total int64) error {
	buf := make([]byte, s.odChunk())
	var pos int64 // start of the current fragment
	for pos < total {
		n, err := io.ReadFull(src, buf)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return err
		}
		if n == 0 || pos+int64(n) > total || (pos+int64(n) < total && n < len(buf)) {
			return errors.New("OneDrive upload: the encrypted size does not match the expected size")
		}
		frag := buf[:n]
		off := 0 // already accepted part of frag
		var lastErr error
		for try := 0; off < n; try++ {
			if try >= odTries {
				return fmt.Errorf("OneDrive upload: giving up after %d tries: %w", odTries, lastErr)
			}
			if try > 0 && !s.wait(ctx, s.od.backoff*time.Duration(try)) {
				return ctx.Err()
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, strings.NewReader(string(frag[off:])))
			if err != nil {
				return stripURL(err)
			}
			start := pos + int64(off)
			req.ContentLength = int64(n - off)
			req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, pos+int64(n)-1, total))
			req.Header.Set("User-Agent", "HomeSphere") // no Authorization: the URL is pre-authenticated
			resp, err := s.remoteClient().Do(req)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				lastErr = stripURL(err)
			} else {
				code := resp.StatusCode
				resp.Body.Close()
				switch {
				case code == http.StatusOK || code == http.StatusCreated:
					if pos+int64(n) != total {
						return errors.New("OneDrive upload: finished early")
					}
					return nil
				case code == http.StatusAccepted:
					off = n
					continue
				case code == http.StatusRequestedRangeNotSatisfiable || code >= 500 || code == http.StatusTooManyRequests:
					lastErr = fmt.Errorf("HTTP %d", code)
				default:
					return fmt.Errorf("OneDrive upload: HTTP %d", code)
				}
			}
			// Resume: ask where the session stands.
			next, err := s.odNextOffset(ctx, uploadURL)
			if err != nil {
				lastErr = err
				continue
			}
			if next < pos || next > pos+int64(n) {
				return fmt.Errorf("OneDrive upload: session expects byte %d, outside the buffered fragment %d-%d", next, pos, pos+int64(n)-1)
			}
			off = int(next - pos)
		}
		pos += int64(n)
	}
	return nil
}
