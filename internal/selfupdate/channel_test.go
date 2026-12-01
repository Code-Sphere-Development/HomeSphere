package selfupdate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStatusChannelFields(t *testing.T) {
	s, dir := newSvc(t)
	writeStatus(t, dir, `{"checked_at":"2026-12-01T11:00:00Z","state":"idle","channel":"beta","channel_pinned":true,
	"current_version":"0.7.0-beta+abcdef123456","target":"v0.8.0","available":true,
	"latest_release":{"tag":"v0.8.0","date":"2026-11-30"},
	"release_url":"https://github.com/Code-Sphere-Development/HomeSphere/releases/tag/v0.8.0"}`)
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Channel != ChannelBeta || !st.ChannelPinned || st.CurrentVersion != "0.7.0-beta+abcdef123456" || st.Target != "v0.8.0" ||
		st.LatestRelease == nil || st.LatestRelease.Tag != "v0.8.0" || st.LatestRelease.Date != "2026-11-30" ||
		st.ReleaseURL != ReleaseURLPrefix+"v0.8.0" {
		t.Fatalf("status %+v", st)
	}
	// A commit as target is fine too.
	writeStatus(t, dir, `{"state":"idle","channel":"beta","target":"abcdef123456"}`)
	if st, _ := s.Status(); st.Target != "abcdef123456" {
		t.Fatalf("sha target %q", st.Target)
	}
}

func TestStatusChannelFieldsAreValidated(t *testing.T) {
	s, dir := newSvc(t)
	// Nothing the host file says about links or tags is taken over unchecked.
	writeStatus(t, dir, `{"state":"idle","channel":"nightly","channel_pinned":true,"current_version":"1.0 <script>","target":"../x",
	"latest_release":{"tag":"v1.0.0-rc.1","date":"2026-11-30"},"release_url":"https://evil.example/x"}`)
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.Channel != "" || st.ChannelPinned || st.CurrentVersion != "" || st.Target != "" || st.LatestRelease != nil || st.ReleaseURL != "" {
		t.Fatalf("invalid fields kept: %+v", st)
	}
	// A valid tag with a foreign URL or a bad date: tag kept, URL and date dropped.
	writeStatus(t, dir, `{"state":"idle","latest_release":{"tag":"v1.2.3","date":"gestern"},"release_url":"https://evil.example/v1.2.3"}`)
	st, _ = s.Status()
	if st.LatestRelease == nil || st.LatestRelease.Tag != "v1.2.3" || st.LatestRelease.Date != "" || st.ReleaseURL != "" {
		t.Fatalf("release %+v url %q", st.LatestRelease, st.ReleaseURL)
	}
	// Without these fields (older host script): defaults.
	writeStatus(t, dir, `{"state":"idle"}`)
	if st, _ := s.Status(); st.Channel != "" || st.LatestRelease != nil {
		t.Fatalf("defaults %+v", st)
	}
}

func TestChannelMarker(t *testing.T) {
	s, _ := newSvc(t)
	marker := filepath.Join(s.requestDir, "channel-beta")
	if s.Channel() != ChannelStable {
		t.Fatal("default must be stable")
	}
	if err := s.SetChannel("nightly", "anna"); err == nil {
		t.Fatal("unknown channel accepted")
	}
	if err := s.SetChannel(ChannelBeta, "anna"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(marker)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 || s.Channel() != ChannelBeta {
		t.Fatalf("marker %v %v channel %s", fi, err, s.Channel())
	}
	if err := s.SetChannel(ChannelBeta, "anna"); err != nil { // idempotent
		t.Fatal(err)
	}
	if err := s.SetChannel(ChannelStable, "anna"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(marker); err == nil || s.Channel() != ChannelStable {
		t.Fatal("marker not removed")
	}
	if err := s.SetChannel(ChannelStable, "anna"); err != nil { // already gone
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(s.requestDir)
	if len(entries) != 0 {
		t.Fatalf("temporary files left: %v", entries)
	}
}

func TestChannelMarkerFollowsNoLinks(t *testing.T) {
	s, _ := newSvc(t)
	if err := s.Ensure(); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(s.requestDir, "channel-beta")
	target := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(target, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, marker); err != nil {
		t.Skip("no symlinks")
	}
	// A link is no marker (the host's find -P -type f ignores it as well).
	if s.Channel() != ChannelStable {
		t.Fatal("a link counts as beta")
	}
	// Setting beta replaces the link by a regular file; the target stays untouched.
	if err := s.SetChannel(ChannelBeta, "anna"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(marker); !fi.Mode().IsRegular() || s.Channel() != ChannelBeta {
		t.Fatalf("marker %v", fi.Mode())
	}
	if b, _ := os.ReadFile(target); string(b) != "precious" {
		t.Fatalf("link target written: %q", b)
	}
	// Removing a link removes the link only.
	_ = os.Remove(marker)
	if err := os.Symlink(target, marker); err != nil {
		t.Fatal(err)
	}
	if err := s.SetChannel(ChannelStable, "anna"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(marker); err == nil {
		t.Fatal("link kept")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "precious" {
		t.Fatalf("link target gone or changed: %q %v", b, err)
	}
	// A directory in the way is replaced when empty.
	if err := os.Mkdir(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.SetChannel(ChannelBeta, "anna"); err != nil {
		t.Fatal(err)
	}
	if s.Channel() != ChannelBeta {
		t.Fatal("directory not replaced")
	}
}

func TestTidyKeepsTheMarker(t *testing.T) {
	s, _ := newSvc(t)
	if err := s.SetChannel(ChannelBeta, "anna"); err != nil {
		t.Fatal(err)
	}
	old := t0.Add(-48 * time.Hour)
	_ = os.Chtimes(filepath.Join(s.requestDir, "channel-beta"), old, old)
	s.Tidy(Status{State: StateRunning})
	if s.Channel() != ChannelBeta {
		t.Fatal("the channel marker is a setting, not a request: Tidy must keep it")
	}
}
