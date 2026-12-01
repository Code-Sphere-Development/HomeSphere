package selfupdate

import (
	"strings"
	"testing"
)

func TestStatusAttentionFields(t *testing.T) {
	s, dir := newSvc(t)
	writeStatus(t, dir, `{"state":"idle","needs_attention":"Release-Tag v1.2.3 wurde auf GitHub verschoben\u0007 – bitte prüfen","blocked_release":"v1.2.3"}`)
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.NeedsAttention != "Release-Tag v1.2.3 wurde auf GitHub verschoben – bitte prüfen" || st.BlockedRelease != "v1.2.3" {
		t.Fatalf("attention %q blocked %q", st.NeedsAttention, st.BlockedRelease)
	}
}

func TestStatusAttentionIsValidated(t *testing.T) {
	s, dir := newSvc(t)
	writeStatus(t, dir, `{"state":"idle","needs_attention":"`+strings.Repeat("x", 2000)+`","blocked_release":"v1.0.0-rc.1; rm -rf /"}`)
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(st.NeedsAttention)) != maxMessageLen || st.BlockedRelease != "" {
		t.Fatalf("attention %d runes, blocked %q", len([]rune(st.NeedsAttention)), st.BlockedRelease)
	}
	writeStatus(t, dir, `{"state":"idle"}`)
	if st, _ := s.Status(); st.NeedsAttention != "" || st.BlockedRelease != "" {
		t.Fatalf("defaults %+v", st)
	}
}
