package policy

import "testing"

func TestTokenScopeAdmin(t *testing.T) {
	// Scopes stored before the Admin right existed parse and have no right.
	for _, raw := range []string{`{}`, `{"read_only":true,"targets":[],"metrics":false}`, `{"read_only":false,"targets":[{"kind":"all"}],"metrics":true}`} {
		s, err := ParseTokenScope([]byte(raw))
		if err != nil || s.Admin {
			t.Errorf("%s: %+v, %v", raw, s, err)
		}
	}
	s, err := ParseTokenScope([]byte(`{"read_only":true,"admin":true}`))
	if err != nil || !s.Admin || !s.ReadOnly {
		t.Fatalf("admin scope: %+v, %v", s, err)
	}
	// Administration cannot be narrowed to targets.
	if _, err := ParseTokenScope([]byte(`{"admin":true,"targets":[{"kind":"all"}]}`)); err == nil {
		t.Error("admin with targets accepted")
	}
}
