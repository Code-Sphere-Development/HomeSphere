package supervisor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testAPI struct{ h http.Handler }

func newTestAPI(t *testing.T, m *Manager, j *Jobs) *testAPI {
	t.Helper()
	return &testAPI{h: NewServer(m, j)}
}

func (a *testAPI) do(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	b, _ := io.ReadAll(rec.Result().Body)
	return rec.Code, string(b)
}

func (a *testAPI) waitJob(t *testing.T, body string) JobResponse {
	t.Helper()
	var ref JobRef
	if err := json.Unmarshal([]byte(body), &ref); err != nil || ref.JobID == "" {
		t.Fatalf("no job ref in %s", body)
	}
	for i := 0; i < 500; i++ {
		_, b := a.do(t, "GET", "/v1/jobs/"+ref.JobID, "")
		var j JobResponse
		_ = json.Unmarshal([]byte(b), &j)
		if j.State != JobRunning {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return JobResponse{}
}

func TestInstallViaAPI(t *testing.T) {
	m, f := newTestManager(t)
	a := newTestAPI(t, m, NewJobs())
	status, body := a.do(t, "POST", "/v1/apps", `{"catalog_id":"node-red"}`)
	if status != http.StatusAccepted {
		t.Fatalf("status %d %s", status, body)
	}
	if j := a.waitJob(t, body); j.State != JobDone || j.Result != "installed" {
		t.Fatalf("job = %+v", j)
	}
	if f.Container("smarthome-app-node-red") == nil {
		t.Error("not installed")
	}
	if status, _ := a.do(t, "POST", "/v1/apps", `{"catalog_id":"nope"}`); status != http.StatusNotFound {
		t.Errorf("unknown id: %d", status)
	}
}

func TestJobBusy409(t *testing.T) {
	m, _ := newTestManager(t)
	j := NewJobs()
	release := make(chan struct{})
	if _, err := j.Start(kuma, func(context.Context, func(string)) (string, error) {
		<-release
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	defer close(release)
	if _, err := j.Start(kuma, nil); err != ErrBusy {
		t.Errorf("err = %v", err)
	}
	a := newTestAPI(t, m, j)
	status, body := a.do(t, "POST", "/v1/apps/uptime-kuma/start", "")
	if status != http.StatusConflict || !strings.Contains(body, `"busy"`) {
		t.Errorf("status %d body %s", status, body)
	}
}

func TestJobsExpireAfterHour(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	j := newJobsWithClock(func() time.Time { return now })
	var done atomic.Bool
	id, err := j.Start("a", func(context.Context, func(string)) (string, error) {
		done.Store(true)
		return "ok", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 500; i++ {
		if g, ok := j.Get(id); ok && g.State == JobDone {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if g, ok := j.Get(id); !ok || g.State != JobDone || g.Result != "ok" {
		t.Fatalf("job = %+v %v", g, ok)
	}
	now = now.Add(59 * time.Minute)
	if _, ok := j.Get(id); !ok {
		t.Error("evicted too early")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := j.Get(id); ok {
		t.Error("not evicted after an hour")
	}
}

func TestServerRejectsUnknownFields(t *testing.T) {
	m, f := newTestManager(t)
	a := newTestAPI(t, m, NewJobs())
	for _, body := range []string{
		`{"catalog_id":"node-red","image":"evil:1"}`,
		`{"catalog_id":"node-red"}{"catalog_id":"node-red"}`,
		`{"catalog_id":"node-red"} x`,
		`not json`,
		`{"catalog_id":"` + strings.Repeat("a", 5000) + `"}`,
	} {
		if status, b := a.do(t, "POST", "/v1/apps", body); status != http.StatusBadRequest || !strings.Contains(b, `"invalid"`) {
			t.Errorf("body %.40s: status %d %s", body, status, b)
		}
	}
	if status, _ := a.do(t, "POST", "/v1/apps/node-red/start?image=x", ""); status != http.StatusBadRequest {
		t.Errorf("unknown query accepted: %d", status)
	}
	if len(f.Mutating()) != 0 {
		t.Errorf("docker was mutated: %+v", f.Mutating())
	}
}

func TestServerLogsTailClamped(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	f.Container("smarthome-app-uptime-kuma").Logs = muxFrame(1, "a\nb\n")
	a := newTestAPI(t, m, NewJobs())
	for q, want := range map[string]string{"99999": "1000", "0": "1", "-5": "1", "7": "7", "": "200"} {
		path := "/v1/apps/uptime-kuma/logs"
		if q != "" {
			path += "?tail=" + q
		}
		status, body := a.do(t, "GET", path, "")
		if status != 200 || !strings.Contains(body, `"a","b"`) {
			t.Fatalf("status %d %s", status, body)
		}
		reqs := f.Requests()
		var last string
		for _, r := range reqs {
			if strings.HasSuffix(r.Path, "/logs") {
				last = r.Query
			}
		}
		if !strings.Contains(last, "tail="+want) {
			t.Errorf("tail %q: docker query %q, want tail=%s", q, last, want)
		}
	}
	if status, _ := a.do(t, "GET", "/v1/apps/uptime-kuma/logs?tail=abc", ""); status != 400 {
		t.Errorf("tail=abc: %d", status)
	}
}

func TestStatusDockerDown(t *testing.T) {
	d := NewDocker("/nonexistent/docker.sock")
	m := NewManager(d, nil)
	a := newTestAPI(t, m, NewJobs())
	status, body := a.do(t, "GET", "/v1/status", "")
	var s StatusResponse
	_ = json.Unmarshal([]byte(body), &s)
	if status != 200 || s.Docker || s.Reason == "" {
		t.Errorf("status %d %+v", status, s)
	}
	if status, body := a.do(t, "GET", "/v1/apps", ""); status != 503 || !strings.Contains(body, "docker_unavailable") {
		t.Errorf("apps: %d %s", status, body)
	}
}

func TestStatusOK(t *testing.T) {
	m, _ := newTestManager(t)
	a := newTestAPI(t, m, NewJobs())
	_, body := a.do(t, "GET", "/v1/status", "")
	var s StatusResponse
	_ = json.Unmarshal([]byte(body), &s)
	if !s.Docker || s.DockerVersion != "27.0.0" {
		t.Errorf("%+v", s)
	}
}

func TestVersionCmp(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
		ok   bool
	}{{"1.46", "1.41", 1, true}, {"1.41", "1.41", 0, true}, {"1.9", "1.41", -1, true}, {"x", "1.41", 0, false}} {
		if got, ok := versionCmp(c.a, c.b); got != c.want || ok != c.ok {
			t.Errorf("%s vs %s = %d,%v", c.a, c.b, got, ok)
		}
	}
}
