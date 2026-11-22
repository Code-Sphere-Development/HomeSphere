package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestIsUniqueViolation(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE u (id TEXT PRIMARY KEY, name TEXT UNIQUE, n INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO u VALUES ('a','x',1)`); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO u VALUES ('b','x',1)`)
	if !IsUniqueViolation(err) {
		t.Fatalf("unique: %v", err)
	}
	_, err = db.Exec(`INSERT INTO u VALUES ('a','y',1)`)
	if !IsUniqueViolation(err) {
		t.Fatalf("primary key: %v", err)
	}
	if _, err = db.Exec(`INSERT INTO u VALUES ('c','z',NULL)`); err == nil || IsUniqueViolation(err) {
		t.Fatalf("not null is no unique violation: %v", err)
	}
	if IsUniqueViolation(errors.New("UNIQUE in text only")) || IsUniqueViolation(nil) {
		t.Fatal("plain error")
	}
}
