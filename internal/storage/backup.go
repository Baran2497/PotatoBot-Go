package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	keepBackups = 7
	backupEvery = 24 * time.Hour
	backupTime  = "2006-01-02_150405"
)

// Only files with exactly such a name are the bot's own; it never touches others.
var backupName = regexp.MustCompile(`^potatobot_(\d{4}-\d{2}-\d{2}_\d{6})\.sqlite$`)

// KeepBackups makes a copy of the database in dir once a day, until ctx ends. If
// that fails, the bot goes on without one and tries again an hour later.
func (db *DB) KeepBackups(ctx context.Context, dir string) {
	for {
		if due(dir, time.Now()) {
			if err := db.backup(ctx, dir, time.Now()); err != nil && ctx.Err() == nil {
				log.Printf("Couldn't back up the database: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// backups are the bot's own copies in dir, oldest first.
func backups(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir) // sorted by name, so by time
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && backupName.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, err
}

func due(dir string, now time.Time) bool {
	all, _ := backups(dir)
	if len(all) == 0 {
		return true
	}
	last, err := time.Parse(backupTime, backupName.FindStringSubmatch(all[len(all)-1])[1])
	return err != nil || now.Sub(last).Abs() >= backupEvery // a clock that was wrong must not stop them
}

// backup writes a copy, checks it, and only then deletes the oldest ones.
func (db *DB) backup(ctx context.Context, dir string, now time.Time) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "potatobot_"+now.UTC().Format(backupTime)+".sqlite")
	unfinished := filepath.Join(dir, "unfinished.tmp")
	if err := os.Remove(unfinished); err != nil && !errors.Is(err, os.ErrNotExist) { // from a crash
		return err
	}
	// SQLite writes into an empty file, so it has the right permissions from the start
	f, err := os.OpenFile(unfinished, os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	defer os.Remove(unfinished) // does nothing after the rename
	// Unlike copying the file, this is safe while the database is in use.
	// shortcut: the bot's other writes wait for it, use a second connection if databases get huge
	if _, err := db.sql.ExecContext(ctx, "VACUUM INTO ?", unfinished); err != nil {
		return err
	}
	if err := check(ctx, unfinished); err != nil {
		return fmt.Errorf("the copy is damaged: %w", err)
	}
	if err := os.Rename(unfinished, path); err != nil {
		return err
	}
	all, err := backups(dir)
	if err != nil {
		return err
	}
	for _, old := range all[:max(len(all)-keepBackups, 0)] {
		if err := os.Remove(filepath.Join(dir, old)); err != nil {
			return err
		}
	}
	return nil
}

// check opens a copy and reads all of it.
func check(ctx context.Context, path string) error {
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer conn.Close()
	var result string
	if err := conn.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	var n int // an empty file is a healthy database too
	return conn.QueryRowContext(ctx, "SELECT count(*) FROM settings").Scan(&n)
}
