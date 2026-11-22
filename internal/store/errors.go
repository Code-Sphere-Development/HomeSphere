package store

import (
	"errors"

	"modernc.org/sqlite"
)

// SQLite extended result codes for constraint violations.
const (
	sqliteConstraintPrimaryKey = 1555
	sqliteConstraintUnique     = 2067
)

// IsUniqueViolation reports whether err is a violated UNIQUE or PRIMARY KEY
// constraint (by the driver's result code, not by the message text).
func IsUniqueViolation(err error) bool {
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	c := se.Code()
	return c == sqliteConstraintUnique || c == sqliteConstraintPrimaryKey
}
