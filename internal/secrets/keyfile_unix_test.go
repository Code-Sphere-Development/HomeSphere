//go:build unix

package secrets

import (
	"os"
	"testing"
)

func TestKeyFileRefusesForeignOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give the key file another owner (run with make test-linux)")
	}
	p := existingKey(t)
	if err := os.Chown(p, 12345, 12345); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, p, "chown")
}
