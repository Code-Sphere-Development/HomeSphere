package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func newSvc(t *testing.T) (*Service, string) {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "status")
	return New(dir, filepath.Join(base, "core", "update"), func() time.Time { return t0 }), dir
}

func writeStatus(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStatusMissingIsEmpty(t *testing.T) {
	s, _ := newSvc(t)
	st, err := s.Status()
	if err != nil || st.State != "" || s.Agent(st) {
		t.Fatalf("missing: %+v %v agent=%v", st, err, s.Agent(st))
	}
}

func TestStatusReadsAndValidates(t *testing.T) {
	s, dir := newSvc(t)
	long := strings.Repeat("ä", 300)
	writeStatus(t, dir, fmt.Sprintf(`{"checked_at":"2026-12-01T11:00:00Z","state":"done","step":"","started_at":"2026-12-01T10:00:00Z",
	"finished_at":"2026-12-01T10:05:00Z","message":"ok\u0007\nline","unknown":{"a":1},
	"current":{"HomeSphere":"abcdef123456","bad name":"abcdef123456","HSP-X":"NOTHEX"},"available":true,
	"commits":[{"repo":"HomeSphere","sha":"abcdef123456","date":"2026-11-30","subject":%q},
	{"repo":"../evil","sha":"abcdef123456","date":"2026-11-30","subject":"x"},
	{"repo":"HSP-X","sha":"zz","date":"2026-11-30","subject":"x"},
	{"repo":"HSP-X","sha":"123456abcdef","date":"yesterday","subject":"x"}]}`, long))
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.State != StateDone || !st.Available || !s.Agent(st) {
		t.Fatalf("status %+v", st)
	}
	if st.Message != "okline" {
		t.Fatalf("message %q", st.Message)
	}
	if len(st.Current) != 1 || st.Current["HomeSphere"] != "abcdef123456" {
		t.Fatalf("current %v", st.Current)
	}
	if len(st.Commits) != 2 || len([]rune(st.Commits[0].Subject)) != maxSubjectLen || st.Commits[1].Date != "" {
		t.Fatalf("commits %+v", st.Commits)
	}
}

func TestStatusRejects(t *testing.T) {
	s, dir := newSvc(t)
	for name, content := range map[string]string{
		"not json":   `nope`,
		"bad state":  `{"state":"exploding"}`,
		"bad step":   `{"state":"running","step":"rm -rf"}`,
		"too large":  `{"state":"idle","message":"` + strings.Repeat("a", maxStatusBytes) + `"}`,
		"wrong type": `{"state":"idle","available":"yes"}`,
	} {
		writeStatus(t, dir, content)
		if _, err := s.Status(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}

func TestStatusRejectsNonRegularFile(t *testing.T) {
	s, dir := newSvc(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, []byte(`{"state":"idle"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "status.json")); err != nil {
		t.Skip("no symlinks")
	}
	if _, err := s.Status(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("symlink: %v", err)
	}
}

func TestCommitLimit(t *testing.T) {
	s, dir := newSvc(t)
	var cs []string
	for i := 0; i < 50; i++ {
		cs = append(cs, fmt.Sprintf(`{"repo":"HomeSphere","sha":"%012x","date":"2026-11-30","subject":"c%d"}`, i+1, i))
	}
	writeStatus(t, dir, `{"state":"idle","commits":[`+strings.Join(cs, ",")+`]}`)
	st, err := s.Status()
	if err != nil || len(st.Commits) != maxCommits || st.Commits[0].Subject != "c0" {
		t.Fatalf("%d commits, err %v", len(st.Commits), err)
	}
}

// Every step homesphere update reports must be accepted, or the whole status
// would be rejected while that step runs.
func TestStepsOfTheHostAreAccepted(t *testing.T) {
	s, dir := newSvc(t)
	for _, step := range []string{"pull", "build", "wait", "plugins", "snapshot", "switch", "health"} {
		writeStatus(t, dir, `{"state":"running","step":"`+step+`","started_at":"2026-12-01T11:50:00Z","checked_at":"2026-12-01T11:00:00Z"}`)
		st, err := s.Status()
		if err != nil || st.Step != step || !st.Running() {
			t.Fatalf("step %s: %+v %v", step, st, err)
		}
	}
}

func TestStaleRunningFails(t *testing.T) {
	s, dir := newSvc(t)
	writeStatus(t, dir, `{"state":"running","step":"build","started_at":"2026-12-01T05:00:00Z","checked_at":"2026-12-01T04:00:00Z"}`)
	st, _ := s.Status()
	if st.State != StateFailed || st.Running() {
		t.Fatalf("stale running: %+v", st)
	}
	writeStatus(t, dir, `{"state":"running","step":"build","started_at":"2026-12-01T11:50:00Z","checked_at":"2026-12-01T04:00:00Z"}`)
	if st, _ := s.Status(); !st.Running() {
		t.Fatalf("fresh running: %+v", st)
	}
}

func TestRunningWithoutStartTimeFails(t *testing.T) {
	s, dir := newSvc(t)
	for _, content := range []string{
		`{"state":"running","step":"build","checked_at":"2026-12-01T11:00:00Z"}`,
		`{"state":"running","step":"build","started_at":"gestern","checked_at":"2026-12-01T11:00:00Z"}`,
	} {
		writeStatus(t, dir, content)
		st, err := s.Status()
		if err != nil || st.State != StateFailed || st.Running() {
			t.Fatalf("%s: %+v %v", content, st, err)
		}
	}
}

func TestAgentFreshness(t *testing.T) {
	s, _ := newSvc(t)
	at := func(d time.Duration) Status { c := t0.Add(d); return Status{CheckedAt: &c} }
	if !s.Agent(at(-12 * time.Hour)) {
		t.Error("12 hours old: agent present")
	}
	if s.Agent(at(-14 * time.Hour)) {
		t.Error("14 hours old: no agent (removed or stopped)")
	}
	if s.Agent(at(48 * time.Hour)) {
		t.Error("in the future: no agent")
	}
	if s.Agent(Status{}) {
		t.Error("never checked: no agent")
	}
}

func TestRequestsAreAtomicAndPrivate(t *testing.T) {
	s, _ := newSvc(t)
	dir := s.requestDir
	if err := s.RequestUpdate("anna\n\"x"); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestCheck("anna"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"request", "check-request"} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", name, fi, err)
		}
	}
	data, _ := os.ReadFile(filepath.Join(dir, "request"))
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil || got["requested_by"] != `anna"x` || got["requested_at"] != "2026-12-01T12:00:00Z" {
		t.Fatalf("content %s (%v)", data, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("temporary files left: %v", entries)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode %v", fi.Mode().Perm())
	}
	// A second request replaces the first.
	if err := s.RequestUpdate("bob"); err != nil {
		t.Fatal(err)
	}
}

func TestRequestsNeverTouchTheStatusDir(t *testing.T) {
	s, dir := newSvc(t)
	if err := s.RequestUpdate("anna"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("status directory created by the core")
	}
}

func TestTidy(t *testing.T) {
	s, _ := newSvc(t)
	if err := s.RequestUpdate("anna"); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestCheck("anna"); err != nil {
		t.Fatal(err)
	}
	exists := func(name string) bool { _, err := os.Lstat(filepath.Join(s.requestDir, name)); return err == nil }
	touch := func(name string, at time.Time) {
		if err := os.Chtimes(filepath.Join(s.requestDir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	touch("request", t0)
	touch("check-request", t0)
	s.Tidy(Status{State: StateIdle})
	if !exists("request") || !exists("check-request") {
		t.Fatal("fresh requests removed while nothing runs")
	}
	// The host took the request: the core removes its files.
	s.Tidy(Status{State: StateRunning})
	if exists("request") || exists("check-request") {
		t.Fatal("requests kept while the update runs")
	}
	// Nobody picked them up: kept for the whole wait of the host service (20 minutes), removed after the TTL.
	if err := s.RequestUpdate("anna"); err != nil {
		t.Fatal(err)
	}
	touch("request", t0.Add(-21*time.Minute))
	s.Tidy(Status{State: StateIdle})
	if !exists("request") {
		t.Fatal("request tidied away while the host service may still wait for the lock")
	}
	touch("request", t0.Add(-26*time.Minute))
	s.Tidy(Status{State: StateIdle})
	if exists("request") {
		t.Fatal("stale request kept")
	}
	// A directory or link named like a request is left alone.
	if err := os.Mkdir(filepath.Join(s.requestDir, "request"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.Tidy(Status{State: StateRunning})
	if !exists("request") {
		t.Fatal("directory removed")
	}
}
