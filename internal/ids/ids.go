// Package ids generates entity identifiers (ULIDs).
package ids

import "github.com/oklog/ulid/v2"

// New returns a new ULID string. ulid.Make is safe for concurrent use.
func New() string {
	return ulid.Make().String()
}
