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

// sqliteBusy is the primary result code of a lock held by another connection.
const sqliteBusy = 5

// IsBusy reports whether err is SQLITE_BUSY, including its extended codes
// (BUSY_RECOVERY 261, BUSY_SNAPSHOT 517, BUSY_TIMEOUT 773), by the driver's
// result code. SQLITE_LOCKED (6) is deliberately not included: without
// shared cache it signals a conflict inside one connection (for example a
// statement dropping a table it is still reading), which a retry reproduces
// every time.
func IsBusy(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code()&0xff == sqliteBusy
}
