package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/secrets"
)

const odTestClient = "0a1b2c3d-1111-2222-3333-444455556666"

var rangeRE = regexp.MustCompile(`^bytes (\d+)-(\d+)/(\d+)$`)

// fakeMS is a fake of the Microsoft identity platform and of the Graph
// parts used for OneDrive; nothing here talks to Microsoft.
type fakeMS struct {
	mu  sync.Mutex
	srv *httptest.Server

	// identity
	pending       int    // "authorization_pending" answers before approval
	deviceError   string // answer to the device polling instead of success
	refresh       string // the refresh token currently valid
	rotate        bool   // every refresh grant issues a new refresh token
	revoked       bool
	access        string // the access token currently valid
	tokens        int
	refreshGrants int
	deviceCalls   int
	scopes        []string

	// graph
	files        map[string][]byte // approot folder
	pageSize     int
	reject401    int // answer the next n Graph calls with 401
	graphCalls   int
	sessions     map[string]*fakeSession
	sessionSeq   int
	putCalls     int
	failPut      map[int]string // PUT call number -> "503", "503stored", "416", "400"
	failAllPut   bool
	dropPut      bool   // close the connection on every upload PUT
	nextLink     string // paging link to answer instead of the real one
	cancelled    int
	authOnUpload bool // an Authorization header reached the upload URL
}

type fakeSession struct {
	name string
	data []byte
	size int64
}

func newFakeMS(t *testing.T) *fakeMS {
	m := &fakeMS{files: map[string][]byte{"other.txt": []byte("x")}, sessions: map[string]*fakeSession{}, failPut: map[int]string{}}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func jsonOut(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (m *fakeMS) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/consumers/oauth2/v2.0/"):
		m.identity(w, r, strings.TrimPrefix(p, "/consumers/oauth2/v2.0/"))
	case strings.HasPrefix(p, "/upload/"):
		m.upload(w, r, strings.TrimPrefix(p, "/upload/"))
	case strings.HasPrefix(p, "/v1.0/me/drive/special/approot"):
		m.graph(w, r, strings.TrimPrefix(p, "/v1.0/me/drive/special/approot"))
	default:
		http.NotFound(w, r)
	}
}

func (m *fakeMS) identity(w http.ResponseWriter, r *http.Request, ep string) {
	_ = r.ParseForm()
	if r.PostForm.Get("client_id") != odTestClient {
		jsonOut(w, 400, map[string]any{"error": "invalid_client"})
		return
	}
	switch ep {
	case "devicecode":
		m.scopes = append(m.scopes, r.PostForm.Get("scope"))
		jsonOut(w, 200, map[string]any{"device_code": "DEV123", "user_code": "ABCD-EFGH", "verification_uri": "https://microsoft.com/devicelogin",
			"expires_in": 900, "interval": 5, "message": "go"})
	case "token":
		switch r.PostForm.Get("grant_type") {
		case "urn:ietf:params:oauth:grant-type:device_code":
			m.deviceCalls++
			if r.PostForm.Get("device_code") != "DEV123" {
				jsonOut(w, 400, map[string]any{"error": "bad_verification_code"})
				return
			}
			if m.deviceError != "" {
				jsonOut(w, 400, map[string]any{"error": m.deviceError, "error_description": "AADSTS70000: nope\r\nTrace ID: x"})
				return
			}
			if m.deviceCalls <= m.pending {
				jsonOut(w, 400, map[string]any{"error": "authorization_pending"})
				return
			}
			m.refresh = "REFRESH-1"
			m.issue(w)
		case "refresh_token":
			m.refreshGrants++
			if m.revoked || r.PostForm.Get("refresh_token") != m.refresh {
				jsonOut(w, 400, map[string]any{"error": "invalid_grant", "error_description": "AADSTS70008: expired"})
				return
			}
			if m.rotate {
				m.refresh = "REFRESH-" + strconv.Itoa(m.refreshGrants+1)
			}
			m.issue(w)
		default:
			jsonOut(w, 400, map[string]any{"error": "unsupported_grant_type"})
		}
	}
}

func (m *fakeMS) issue(w http.ResponseWriter) {
	m.tokens++
	m.access = "ACCESS-" + strconv.Itoa(m.tokens)
	jsonOut(w, 200, map[string]any{"access_token": m.access, "refresh_token": m.refresh, "expires_in": 3600, "token_type": "Bearer"})
}

func (m *fakeMS) graph(w http.ResponseWriter, r *http.Request, rest string) {
	m.graphCalls++
	if m.reject401 > 0 {
		m.reject401--
		jsonOut(w, 401, map[string]any{"error": map[string]any{"code": "InvalidAuthenticationToken"}})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+m.access || m.access == "" {
		jsonOut(w, 401, map[string]any{"error": map[string]any{"code": "InvalidAuthenticationToken"}})
		return
	}
	switch {
	case rest == "":
		jsonOut(w, 200, map[string]any{"id": "approot"})
	case rest == ":/HomeSphere:/children" && r.Method == http.MethodGet:
		var names []string
		for n := range m.files {
			names = append(names, n)
		}
		sort.Strings(names)
		start := 0
		if v := r.URL.Query().Get("skip"); v != "" {
			start, _ = strconv.Atoi(v)
		}
		end := len(names)
		out := map[string]any{}
		if m.pageSize > 0 && start+m.pageSize < end {
			end = start + m.pageSize
			out["@odata.nextLink"] = m.srv.URL + "/v1.0/me/drive/special/approot:/HomeSphere:/children?skip=" + strconv.Itoa(end)
		}
		if m.nextLink != "" {
			out["@odata.nextLink"] = m.nextLink
		}
		items := []map[string]any{}
		for _, n := range names[start:end] {
			items = append(items, map[string]any{"name": n})
		}
		out["value"] = items
		jsonOut(w, 200, out)
	case strings.HasPrefix(rest, ":/HomeSphere/") && strings.HasSuffix(rest, ":/createUploadSession") && r.Method == http.MethodPost:
		name := strings.TrimSuffix(strings.TrimPrefix(rest, ":/HomeSphere/"), ":/createUploadSession")
		m.sessionSeq++
		id := "s" + strconv.Itoa(m.sessionSeq)
		m.sessions[id] = &fakeSession{name: name}
		jsonOut(w, 200, map[string]any{"uploadUrl": m.srv.URL + "/upload/" + id + "?tempauth=SECRET-UPLOAD-TOKEN"})
	case strings.HasPrefix(rest, ":/HomeSphere/") && r.Method == http.MethodDelete:
		name := strings.TrimPrefix(rest, ":/HomeSphere/")
		if _, ok := m.files[name]; !ok {
			jsonOut(w, 404, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
			return
		}
		delete(m.files, name)
		w.WriteHeader(204)
	default:
		http.NotFound(w, r)
	}
}

func (m *fakeMS) upload(w http.ResponseWriter, r *http.Request, id string) {
	if r.Header.Get("Authorization") != "" {
		m.authOnUpload = true
	}
	s := m.sessions[id]
	if s == nil {
		jsonOut(w, 404, map[string]any{"error": map[string]any{"code": "itemNotFound"}})
		return
	}
	switch r.Method {
	case http.MethodDelete:
		m.cancelled++
		delete(m.sessions, id)
		w.WriteHeader(204)
	case http.MethodGet:
		jsonOut(w, 200, map[string]any{"nextExpectedRanges": []string{strconv.Itoa(len(s.data)) + "-"}})
	case http.MethodPut:
		m.putCalls++
		body, _ := io.ReadAll(r.Body)
		cr := rangeRE.FindStringSubmatch(r.Header.Get("Content-Range"))
		if cr == nil {
			jsonOut(w, 400, map[string]any{"error": map[string]any{"code": "invalidRange"}})
			return
		}
		from, _ := strconv.Atoi(cr[1])
		to, _ := strconv.Atoi(cr[2])
		total, _ := strconv.Atoi(cr[3])
		if to-from+1 != len(body) {
			jsonOut(w, 400, map[string]any{"error": map[string]any{"code": "invalidRange"}})
			return
		}
		if m.dropPut {
			if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
				c.Close()
			}
			return
		}
		mode := m.failPut[m.putCalls]
		if m.failAllPut {
			mode = "503"
		}
		switch mode {
		case "503":
			w.WriteHeader(503)
			return
		case "416":
			jsonOut(w, 416, map[string]any{"error": map[string]any{"code": "invalidRange"}})
			return
		case "400":
			jsonOut(w, 400, map[string]any{"error": map[string]any{"code": "invalidRequest"}})
			return
		}
		if from != len(s.data) { // only the next expected byte is accepted
			jsonOut(w, 416, map[string]any{"nextExpectedRanges": []string{strconv.Itoa(len(s.data)) + "-"}})
			return
		}
		s.data = append(s.data, body...)
		if mode == "503stored" { // the answer is lost, the data arrived
			w.WriteHeader(503)
			return
		}
		if len(s.data) == total {
			m.files[s.name] = s.data
			delete(m.sessions, id)
			jsonOut(w, 201, map[string]any{"name": s.name})
			return
		}
		jsonOut(w, 202, map[string]any{"nextExpectedRanges": []string{strconv.Itoa(len(s.data)) + "-"}})
	}
}

func (m *fakeMS) names() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for n := range m.files {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func odFixture(t *testing.T) (*fixture, *fakeMS) {
	f := newFixture(t)
	f.svc.cfg.Box = f.box
	f.svc.cfg.SecretKey = func() ([]byte, error) { return secrets.ReadKeyFile(f.layout.SecretKey()) }
	m := newFakeMS(t)
	f.svc.remoteHTTP = m.srv.Client()
	f.svc.od.loginBase = m.srv.URL
	f.svc.od.graphBase = m.srv.URL + "/v1.0"
	f.svc.od.poll = time.Millisecond
	f.svc.od.chunk = 4096
	return f, m
}

func odConfigure(t *testing.T, f *fixture) {
	t.Helper()
	if _, err := f.svc.SetRemote(context.Background(), RemoteInput{Kind: RemoteOneDrive, ClientID: odTestClient, Enabled: true}); err != nil {
		t.Fatal(err)
	}
}

func odWaitStatus(t *testing.T, f *fixture, want string) DeviceLoginStatus {
	t.Helper()
	for i := 0; i < 2000; i++ {
		if st := f.svc.OneDriveLoginStatus(); st.Status == want {
			return st
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("login status %+v, want %s", f.svc.OneDriveLoginStatus(), want)
	return DeviceLoginStatus{}
}

// odConnect configures OneDrive and completes the device login.
func odConnect(t *testing.T, f *fixture) {
	t.Helper()
	odConfigure(t, f)
	if _, err := f.svc.StartOneDriveLogin(context.Background()); err != nil {
		t.Fatal(err)
	}
	odWaitStatus(t, f, "done")
}

func TestOneDriveConfigValidation(t *testing.T) {
	f, _ := odFixture(t)
	ctx := context.Background()
	for _, in := range []RemoteInput{
		{Kind: RemoteOneDrive, ClientID: ""},
		{Kind: RemoteOneDrive, ClientID: "not-a-guid"},
		{Kind: RemoteOneDrive, ClientID: odTestClient, Tenant: "evil.example.com"},
	} {
		if _, err := f.svc.SetRemote(ctx, in); !errors.Is(err, ErrRemoteInvalid) {
			t.Errorf("%+v accepted: %v", in, err)
		}
	}
	if _, err := f.svc.StartOneDriveLogin(ctx); !errors.Is(err, ErrRemoteNotConfigured) {
		t.Fatalf("login without target: %v", err)
	}
	v, err := f.svc.SetRemote(ctx, RemoteInput{Kind: RemoteOneDrive, ClientID: " " + odTestClient + " ", Enabled: true})
	if err != nil || v.Kind != RemoteOneDrive || v.ClientID != odTestClient || v.Tenant != "consumers" || v.Connected || v.URL != "" {
		t.Fatalf("set: %+v %v", v, err)
	}
	// Not signed in: the connection test says so and nothing is contacted.
	if err := f.svc.TestRemote(ctx); err == nil || !strings.Contains(err.Error(), "not signed in") {
		t.Fatalf("test unsigned: %v", err)
	}
}

func TestOneDriveDeviceLoginStoresSealedRefreshToken(t *testing.T) {
	f, m := odFixture(t)
	ctx := context.Background()
	odConfigure(t, f)
	m.pending = 2
	d, err := f.svc.StartOneDriveLogin(ctx)
	if err != nil || d.UserCode != "ABCD-EFGH" || d.VerificationURI != "https://microsoft.com/devicelogin" || d.ExpiresIn != 900 {
		t.Fatalf("start: %+v %v", d, err)
	}
	if st := f.svc.OneDriveLoginStatus(); st.Status != "pending" && st.Status != "done" {
		t.Fatalf("status right after start: %+v", st)
	}
	odWaitStatus(t, f, "done")
	m.mu.Lock()
	calls, scopes := m.deviceCalls, strings.Join(m.scopes, "|")
	m.mu.Unlock()
	if calls != 3 {
		t.Errorf("device polls: %d, want 3 (2 pending, then approved)", calls)
	}
	if scopes != "offline_access Files.ReadWrite.AppFolder" {
		t.Errorf("scope: %q", scopes)
	}
	var sealed string
	_ = f.db.QueryRow(`SELECT refresh_token_sealed FROM backup_remote`).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, "REFRESH-1") {
		t.Fatalf("refresh token stored as %q", sealed)
	}
	if open, err := f.box.Open(sealed); err != nil || string(open) != "REFRESH-1" {
		t.Fatalf("sealed token: %q %v", open, err)
	}
	v, _ := f.svc.Remote(ctx)
	if !v.Connected || v.HasPassword {
		t.Fatalf("view: %+v", v)
	}
	// Saving again with the same app keeps the login; another app drops it.
	if v, _ = f.svc.SetRemote(ctx, RemoteInput{Kind: RemoteOneDrive, ClientID: strings.ToUpper(odTestClient), Enabled: false}); !v.Connected || v.Enabled {
		t.Fatalf("same app: %+v", v)
	}
	if v, _ = f.svc.SetRemote(ctx, RemoteInput{Kind: RemoteOneDrive, ClientID: odTestClient, Tenant: "common", Enabled: true}); v.Connected {
		t.Fatalf("other tenant keeps the token: %+v", v)
	}
	// A webdav target replaces it for good.
	pw := "x"
	f.svc.SetRemote(ctx, RemoteInput{URL: "https://cloud.example/dav/", Username: "a", Password: &pw, Enabled: true})
	var n int
	_ = f.db.QueryRow(`SELECT count(*) FROM backup_remote WHERE client_id <> '' OR refresh_token_sealed <> ''`).Scan(&n)
	if n != 0 {
		t.Fatal("OneDrive settings survived a switch to WebDAV")
	}
}

func TestOneDriveDeviceLoginFailures(t *testing.T) {
	for errCode, want := range map[string]string{
		"authorization_declined": "declined",
		"expired_token":          "expired",
		"invalid_scope":          "invalid_scope",
	} {
		t.Run(errCode, func(t *testing.T) {
			f, m := odFixture(t)
			odConfigure(t, f)
			m.deviceError = errCode
			if _, err := f.svc.StartOneDriveLogin(context.Background()); err != nil {
				t.Fatal(err)
			}
			st := odWaitStatus(t, f, "error")
			if !strings.Contains(st.Error, want) || strings.ContainsAny(st.Error, "\r\n") {
				t.Fatalf("error: %q", st.Error)
			}
			if v, _ := f.svc.Remote(context.Background()); v.Connected {
				t.Fatal("connected after a failed login")
			}
		})
	}
	t.Run("unknown app", func(t *testing.T) {
		f, _ := odFixture(t)
		if _, err := f.svc.SetRemote(context.Background(), RemoteInput{Kind: RemoteOneDrive, ClientID: "ffffffff-1111-2222-3333-444455556666", Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.StartOneDriveLogin(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid_client") {
			t.Fatalf("start: %v", err)
		}
	})
	t.Run("target changed while waiting", func(t *testing.T) {
		f, m := odFixture(t)
		odConfigure(t, f)
		m.pending = 1 << 30
		if _, err := f.svc.StartOneDriveLogin(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.DeleteRemote(context.Background()); err != nil {
			t.Fatal(err)
		}
		if st := f.svc.OneDriveLoginStatus(); st.Status != "none" {
			t.Fatalf("status after delete: %+v", st)
		}
	})
}

func TestOneDriveTokenRefreshRotationAndRevocation(t *testing.T) {
	f, m := odFixture(t)
	ctx := context.Background()
	odConnect(t, f)
	m.mu.Lock()
	m.rotate = true
	m.mu.Unlock()
	if err := f.svc.TestRemote(ctx); err != nil {
		t.Fatalf("test: %v", err)
	}
	// The access token is cached; the rotated refresh token is stored.
	if err := f.svc.TestRemote(ctx); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	grants, current := m.refreshGrants, m.refresh
	m.mu.Unlock()
	if grants != 1 {
		t.Errorf("refresh grants: %d, want 1 (cached)", grants)
	}
	var sealed string
	_ = f.db.QueryRow(`SELECT refresh_token_sealed FROM backup_remote`).Scan(&sealed)
	if open, _ := f.box.Open(sealed); string(open) != current || current == "REFRESH-1" {
		t.Fatalf("stored %q, current %q", open, current)
	}
	// An expired access token is renewed.
	f.clock.add(2 * time.Hour)
	if err := f.svc.TestRemote(ctx); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	grants = m.refreshGrants
	m.mu.Unlock()
	if grants != 2 {
		t.Errorf("refresh grants after expiry: %d, want 2", grants)
	}
	// A 401 from Graph renews the token once and retries.
	m.mu.Lock()
	m.reject401 = 1
	m.mu.Unlock()
	if err := f.svc.TestRemote(ctx); err != nil {
		t.Fatalf("after 401: %v", err)
	}
	m.mu.Lock()
	grants = m.refreshGrants
	m.mu.Unlock()
	if grants != 3 {
		t.Errorf("refresh grants after 401: %d, want 3", grants)
	}
	// A revoked login asks for a new sign-in.
	m.mu.Lock()
	m.revoked = true
	m.mu.Unlock()
	f.clock.add(2 * time.Hour)
	if err := f.svc.TestRemote(ctx); !errors.Is(err, ErrOneDriveLoginExpired) {
		t.Fatalf("revoked: %v", err)
	}
}

func TestOneDriveListPagesAndMissingFolder(t *testing.T) {
	f, m := odFixture(t)
	odConnect(t, f)
	r, err := f.svc.loadRemote(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.pageSize = 2
	for i := 1; i <= 5; i++ {
		m.files[fmt.Sprintf("smarthome-2026112%d-030000.db%s", i, EncryptedSuffix)] = nil
	}
	m.mu.Unlock()
	got, err := f.svc.odList(context.Background(), r)
	if err != nil || len(got) != 5 || !sort.StringsAreSorted(got) {
		t.Fatalf("list: %v %v", got, err)
	}
}

func TestOneDriveUploadChunksResumeAndRetention(t *testing.T) {
	f, m := odFixture(t)
	ctx := context.Background()
	odConnect(t, f)
	if err := f.svc.TestRemote(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.settings.Set(ctx, SettingKeep, 2); err != nil {
		t.Fatal(err)
	}
	// Faults: a lost answer for a stored fragment, a rejected fragment,
	// an out-of-sync answer (416) and a server error.
	m.mu.Lock()
	m.failPut = map[int]string{2: "503", 3: "503stored", 5: "416", 6: "503"}
	m.mu.Unlock()

	var made []string
	var last Info
	for i := 0; i < 3; i++ {
		info, err := f.svc.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		last = info
		made = append(made, info.Name+EncryptedSuffix)
		f.svc.remoteWG.Wait()
		f.clock.add(time.Hour)
		if i == 0 {
			m.mu.Lock()
			puts := m.putCalls
			m.mu.Unlock()
			if puts < 8 {
				t.Fatalf("only %d PUTs: the backup is smaller than the chunks used here", puts)
			}
		}
	}
	// The two newest stay (backup_keep); a foreign file is left alone.
	want := []string{"other.txt", made[1], made[2]}
	if got := m.names(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("remote files: %v, want %v", got, want)
	}
	m.mu.Lock()
	enc, authOnUpload := m.files[last.Name+EncryptedSuffix], m.authOnUpload
	m.mu.Unlock()
	if authOnUpload {
		t.Error("the access token was sent to the upload URL")
	}
	// Despite the faults the file arrived complete and intact.
	plain, _ := os.ReadFile(f.layout.Backups() + "/" + last.Name)
	var out bytes.Buffer
	key, _ := f.svc.cfg.SecretKey()
	if err := Decrypt(&out, bytes.NewReader(enc), key); err != nil || !bytes.Equal(out.Bytes(), plain) {
		t.Fatalf("decrypt: %v (equal: %v)", err, bytes.Equal(out.Bytes(), plain))
	}
	if int64(len(enc)) != encryptedSize(int64(len(plain))) {
		t.Fatalf("size %d, want %d", len(enc), encryptedSize(int64(len(plain))))
	}
	if v, _ := f.svc.Remote(ctx); v.LastError != "" || v.LastFile != last.Name+EncryptedSuffix || v.LastOKAt == nil {
		t.Fatalf("status: %+v", v)
	}
	if ps := f.svc.Problems(ctx); len(ps) != 0 {
		t.Fatalf("problems: %+v", ps)
	}
}

func TestOneDriveUploadErrors(t *testing.T) {
	ctx := context.Background()
	t.Run("persistent server error gives up and frees the session", func(t *testing.T) {
		f, m := odFixture(t)
		odConnect(t, f)
		m.mu.Lock()
		m.failAllPut = true
		m.mu.Unlock()
		if _, err := f.svc.Create(ctx); err != nil {
			t.Fatal(err)
		}
		f.svc.remoteWG.Wait()
		m.mu.Lock()
		puts, cancelled := m.putCalls, m.cancelled
		m.mu.Unlock()
		if puts != odTries || cancelled != 1 {
			t.Errorf("PUTs %d (want %d), cancelled sessions %d", puts, odTries, cancelled)
		}
		v, _ := f.svc.Remote(ctx)
		if !strings.Contains(v.LastError, "giving up") || !strings.Contains(v.LastError, "503") {
			t.Fatalf("last error: %q", v.LastError)
		}
		if ps := f.svc.Problems(ctx); len(ps) != 1 || ps[0].Kind != "backup_remote_failed" {
			t.Fatalf("problems: %+v", ps)
		}
	})
	t.Run("client error is not retried", func(t *testing.T) {
		f, m := odFixture(t)
		odConnect(t, f)
		m.mu.Lock()
		m.failPut = map[int]string{1: "400"}
		m.mu.Unlock()
		f.svc.Create(ctx)
		f.svc.remoteWG.Wait()
		m.mu.Lock()
		puts := m.putCalls
		m.mu.Unlock()
		if v, _ := f.svc.Remote(ctx); puts != 1 || !strings.Contains(v.LastError, "HTTP 400") {
			t.Fatalf("PUTs %d, error %q", puts, v.LastError)
		}
	})
	t.Run("revoked login is reported", func(t *testing.T) {
		f, m := odFixture(t)
		odConnect(t, f)
		m.mu.Lock()
		m.revoked = true
		m.mu.Unlock()
		f.clock.add(2 * time.Hour)
		f.svc.Create(ctx)
		f.svc.remoteWG.Wait()
		if v, _ := f.svc.Remote(ctx); !strings.Contains(v.LastError, "sign in with Microsoft again") {
			t.Fatalf("last error: %q", v.LastError)
		}
	})
	t.Run("no tokens in the recorded error", func(t *testing.T) {
		f, m := odFixture(t)
		odConnect(t, f)
		m.mu.Lock()
		m.failAllPut = true
		m.mu.Unlock()
		f.svc.Create(ctx)
		f.svc.remoteWG.Wait()
		v, _ := f.svc.Remote(ctx)
		if strings.Contains(v.LastError, "REFRESH") || strings.Contains(v.LastError, "ACCESS") {
			t.Fatalf("token in error: %q", v.LastError)
		}
	})
}

func TestOneDriveChunkSizeDefaultIsValid(t *testing.T) {
	if odChunkDefault%odChunkUnit != 0 || odChunkDefault > 60<<20 {
		t.Fatalf("default fragment %d", odChunkDefault)
	}
}

// The upload URL is pre-authenticated: its token must not reach the
// recorded error or the log, not even through a transport error.
func TestOneDriveUploadURLNeverRecorded(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	f, m := odFixture(t)
	ctx := context.Background()
	odConnect(t, f)
	m.mu.Lock()
	m.dropPut = true
	m.mu.Unlock()
	if _, err := f.svc.Create(ctx); err != nil {
		t.Fatal(err)
	}
	f.svc.remoteWG.Wait()
	v, _ := f.svc.Remote(ctx)
	if v.LastError == "" {
		t.Fatal("no error recorded")
	}
	for _, leak := range []string{"SECRET-UPLOAD-TOKEN", "tempauth", "/upload/"} {
		if strings.Contains(v.LastError, leak) || strings.Contains(logs.String(), leak) {
			t.Fatalf("%q leaked:\nlast_error: %s\nlog: %s", leak, v.LastError, logs.String())
		}
	}
	err := stripURL(&url.Error{Op: "Put", URL: "https://x/?tempauth=SECRET", Err: io.EOF})
	if strings.Contains(err.Error(), "SECRET") || !errors.Is(err, io.EOF) {
		t.Fatalf("stripURL: %v", err)
	}
}

func TestOneDriveRefusesForeignPagingLink(t *testing.T) {
	for _, link := range []string{
		"https://evil.example/v1.0/me/drive/special/approot:/HomeSphere:/children?skip=2",
		"http://127.0.0.1:1/x",
		"//evil.example/x",
		"/relative",
	} {
		f, m := odFixture(t)
		odConnect(t, f)
		m.mu.Lock()
		m.nextLink = link
		m.mu.Unlock()
		r, err := f.svc.loadRemote(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.odList(context.Background(), r); err == nil || !strings.Contains(err.Error(), "paging link") {
			t.Errorf("%q followed: %v", link, err)
		}
	}
}
