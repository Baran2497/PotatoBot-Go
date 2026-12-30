package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// A database from before roles, playlists, warnings, reminders and locks opens by
// itself, keeps what's in it, and nothing new is switched on.
func TestDatabaseFromLastVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "enmap.sqlite")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE TABLE points (key TEXT PRIMARY KEY, value TEXT)", "CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT)",
		"CREATE TABLE warnings (key TEXT PRIMARY KEY, value TEXT)", "CREATE TABLE blacklist (key TEXT PRIMARY KEY, value TEXT)",
		`INSERT INTO settings VALUES ('1', '{"globalXpMultiplier":2,"filterBlock":["x"],"filterAllow":[],"lockdown":null,"modRoles":["5"],"logChannel":"6"}')`,
		`INSERT INTO warnings VALUES ('1-2', '3')`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		s := db.Settings(1)
		if s.GlobalXPMultiplier != 2 || len(s.ModRoles) != 1 || s.LogChannel != 6 || db.Warnings(1, 2) != 3 {
			t.Errorf("lost something: %+v", s)
		}
		if s.Rewards != nil || s.Greeting != nil || s.NewRole != 0 || s.RoleMenu != nil || s.Locked != nil {
			t.Errorf("something new is on: %+v", s)
		}
		for _, table := range []string{"playlists", "modwarnings", "reminders"} {
			if err := db.Put(table, "k", "v"); err != nil {
				t.Error(err)
			}
			if v, err := db.Get(table, "k"); v != "v" || err != nil {
				t.Errorf("%s: %q, %v", table, v, err)
			}
		}
		db.Close()
	}
}
