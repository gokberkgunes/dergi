// Package sqlite reads other programs' databases (Zotero, zathura, sioyek)
// with the sqlite3 command, never changing them. Each is copied to a temp
// folder first, journal included, so the program may stay open and sqlite3
// never waits on its lock.
package sqlite

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// DB is a copy of a database, to query.
type DB struct {
	path string
	dir  string
}

// Open copies the database at path. Close removes the copy.
func Open(path string) (*DB, error) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return nil, errors.New("needs sqlite3")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "raf-db-")
	if err != nil {
		return nil, err
	}
	db := &DB{path: filepath.Join(dir, filepath.Base(path)), dir: dir}
	for _, ext := range []string{"", "-journal", "-wal"} {
		b, err := os.ReadFile(path + ext)
		if err != nil && ext != "" {
			continue
		}
		if err == nil {
			err = os.WriteFile(db.path+ext, b, 0o600)
		}
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}

// Close removes the copy.
func (db *DB) Close() { os.RemoveAll(db.dir) }

// Query runs one sql statement and reads its rows into out, a pointer to
// a slice of structs (columns match fields by name, any case).
func (db *DB) Query(sql string, out any) error {
	cmd := exec.Command("sqlite3", "-json", db.path, sql)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("sqlite3: %s", strings.TrimSpace(stderr.String()+" "+err.Error()))
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil // no rows
	}
	return json.Unmarshal(b, out)
}
