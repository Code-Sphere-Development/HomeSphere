package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/secrets"
)

// fakeDAV is a WebDAV directory /backups/ with basic auth.
type fakeDAV struct {
	mu    sync.Mutex
	files map[string][]byte
	fail  bool
	srv   *httptest.Server
}

func newFakeDAV(t *testing.T) *fakeDAV {
	d := &fakeDAV{files: map[string][]byte{"notes.txt": []byte("x")}}
	d.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if u, p, ok := r.BasicAuth(); !ok || u != "anna" || p != "geheim" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if d.fail {
			w.WriteHeader(http.StatusInsufficientStorage)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/backups/")
		switch r.Method {
		case "PROPFIND":
			var b strings.Builder
			b.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/backups/</d:href></d:response>`)
			for n := range d.files {
				fmt.Fprintf(&b, `<d:response><d:href>/backups/%s</d:href></d:response>`, n)
			}
			b.WriteString(`</d:multistatus>`)
			w.WriteHeader(http.StatusMultiStatus)
			io.WriteString(w, b.String())
		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			d.files[name] = data
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			delete(d.files, name)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *fakeDAV) names() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for n := range d.files {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func remoteFixture(t *testing.T) (*fixture, *fakeDAV) {
	f := newFixture(t)
	f.svc.cfg.Box = f.box
	f.svc.cfg.SecretKey = func() ([]byte, error) { return secrets.ReadKeyFile(f.layout.SecretKey()) }
	d := newFakeDAV(t)
	f.svc.remoteHTTP = d.srv.Client()
	return f, d
}

func TestRemoteConfigKeepsPasswordSealed(t *testing.T) {
	f, d := remoteFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Remote(ctx); !errors.Is(err, ErrRemoteNotConfigured) {
		t.Fatalf("unset: %v", err)
	}
	for _, bad := range []string{"ftp://x/", "https://user:pw@x/", "https://x/?a=1", "not a url"} {
		if _, err := f.svc.SetRemote(ctx, RemoteInput{URL: bad}); !errors.Is(err, ErrRemoteInvalid) {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
	pw := "geheim"
	v, err := f.svc.SetRemote(ctx, RemoteInput{URL: d.srv.URL + "/backups", Username: "anna", Password: &pw, Enabled: true})
	if err != nil || !v.HasPassword || v.URL != d.srv.URL+"/backups/" {
		t.Fatalf("set: %+v %v", v, err)
	}
	var sealed string
	_ = f.db.QueryRow(`SELECT password_sealed FROM backup_remote`).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, pw) {
		t.Fatalf("password stored as %q", sealed)
	}
	// Saving without a password keeps it.
	if v, err = f.svc.SetRemote(ctx, RemoteInput{URL: d.srv.URL + "/backups/", Username: "anna", Enabled: true}); err != nil || !v.HasPassword {
		t.Fatalf("keep: %+v %v", v, err)
	}
	if err := f.svc.TestRemote(ctx); err != nil {
		t.Fatalf("test: %v", err)
	}
	// Another server or user needs the password again (it is not sent elsewhere).
	for _, in := range []RemoteInput{
		{URL: "https://evil.example/dav/", Username: "anna", Enabled: true},
		{URL: d.srv.URL + "/backups/", Username: "bert", Enabled: true},
	} {
		if _, err := f.svc.SetRemote(ctx, in); !errors.Is(err, ErrRemoteInvalid) {
			t.Fatalf("%+v without password: %v", in, err)
		}
	}
	// Another directory on the same server keeps it.
	if v, err = f.svc.SetRemote(ctx, RemoteInput{URL: d.srv.URL + "/backups/", Username: "anna", Enabled: false}); err != nil || !v.HasPassword {
		t.Fatalf("same origin: %+v %v", v, err)
	}
	wrong := "falsch"
	f.svc.SetRemote(ctx, RemoteInput{URL: d.srv.URL + "/backups/", Username: "anna", Password: &wrong, Enabled: true})
	if err := f.svc.TestRemote(ctx); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong password: %v", err)
	}
}

func TestBackupsUploadedEncryptedAndKept(t *testing.T) {
	f, d := remoteFixture(t)
	ctx := context.Background()
	pw := "geheim"
	if _, err := f.svc.SetRemote(ctx, RemoteInput{URL: d.srv.URL + "/backups/", Username: "anna", Password: &pw, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.settings.Set(ctx, SettingKeep, 2); err != nil {
		t.Fatal(err)
	}
	var last Info
	var made []string
	for i := 0; i < 3; i++ {
		info, err := f.svc.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		last = info
		made = append(made, info.Name+EncryptedSuffix)
		f.svc.remoteWG.Wait()
		f.clock.add(time.Hour)
	}
	// The two newest stay (backup_keep); a foreign file is left alone.
	if got, want := d.names(), []string{"notes.txt", made[1], made[2]}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("remote files: %v, want %v", got, want)
	}
	// The upload is encrypted; the key of the installation opens it, and
	// an uploaded encrypted backup is staged as the plain database.
	enc := d.files[last.Name+EncryptedSuffix]
	plain, _ := os.ReadFile(f.layout.Backups() + "/" + last.Name)
	if bytes.Contains(enc, []byte("SQLite format 3")) || !bytes.HasPrefix(enc, []byte(EncryptedMagic)) {
		t.Fatal("uploaded in the clear")
	}
	if err := f.svc.StageUpload(bytes.NewReader(enc)); err != nil {
		t.Fatalf("stage encrypted: %v", err)
	}
	staged, _ := os.ReadFile(f.layout.RestorePending())
	if !bytes.Equal(staged, gunzipBytes(t, plain)) {
		t.Fatal("staged file differs from the backup")
	}
	if v, _ := f.svc.Remote(ctx); v.LastOKAt == nil || v.LastFile != last.Name+EncryptedSuffix || v.LastError != "" {
		t.Fatalf("status: %+v", v)
	}

	// A failing target is a health warning until it works again.
	d.mu.Lock()
	d.fail = true
	d.mu.Unlock()
	f.svc.Create(ctx)
	f.svc.remoteWG.Wait()
	if ps := f.svc.Problems(ctx); len(ps) != 1 || ps[0].Kind != "backup_remote_failed" {
		t.Fatalf("problems: %+v", ps)
	}
	if v, _ := f.svc.Remote(ctx); !strings.Contains(v.LastError, "507") {
		t.Fatalf("last error: %+v", v)
	}
	// A damaged encrypted upload is refused.
	broken := append([]byte{}, enc...)
	broken[len(broken)-3] ^= 1
	if err := f.svc.StageUpload(bytes.NewReader(broken)); !errors.Is(err, ErrInvalidBackup) {
		t.Fatalf("damaged upload: %v", err)
	}
}
