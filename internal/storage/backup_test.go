package storage

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBackups(t *testing.T) {
	db := NewDB(t)
	dir := filepath.Join(t.TempDir(), "data", "it's 100% mine", "backups")
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	names := func() []string {
		all, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range all {
			out = append(out, e.Name())
		}
		return out
	}
	if !due(dir, now) {
		t.Error("the first one isn't due")
	}
	for day := range 9 {
		db.SetWarnings(1, 2, int64(day+1)) // in use: this is still in the -wal file
		at := now.AddDate(0, 0, day)
		if err := db.backup(t.Context(), dir, at); err != nil {
			t.Fatal(err)
		}
		if due(dir, at.Add(23*time.Hour)) || !due(dir, at.Add(24*time.Hour)) || !due(dir, at.AddDate(-1, 0, 0)) {
			t.Error("the wrong time for the next one")
		}
		if day == 0 { // files that aren't the bot's, also if they look like it
			for _, name := range []string{"mine.sqlite", "potatobot_2020-01-01_000000.sqlite.old", "my potatobot_2020-01-01_000000.sqlite", "enmap.sqlite"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(filepath.Join(dir, "potatobot_2020-01-01_000000.sqlite"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	got := names()
	want := []string{"enmap.sqlite", "mine.sqlite", "my potatobot_2020-01-01_000000.sqlite", "potatobot_2020-01-01_000000.sqlite", "potatobot_2020-01-01_000000.sqlite.old"}
	for day := 2; day < 9; day++ {
		want = append(want, fmt.Sprintf("potatobot_2026-01-%02d_120000.sqlite", day+1))
	}
	if !slices.Equal(got, want) {
		t.Errorf("files:\n%s", strings.Join(got, "\n"))
	}
	last := filepath.Join(dir, want[len(want)-1])
	if runtime.GOOS != "windows" {
		for file, mode := range map[string]os.FileMode{dir: 0o700, last: 0o600} {
			if info, err := os.Stat(file); err != nil || info.Mode().Perm() != mode {
				t.Errorf("%s can be read by others: %v %v", filepath.Base(file), info.Mode(), err)
			}
		}
	}

	// restoring: the copy is a complete database by itself
	copied, err := Open(last)
	if err != nil {
		t.Fatal(err)
	}
	if n := copied.Warnings(1, 2); n != 9 {
		t.Errorf("the copy has %d warnings", n)
	}
	copied.Close()

	// one that fails deletes nothing, and leaves nothing behind
	before := names()
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if db.backup(stopped, dir, now.AddDate(0, 0, 20)) == nil {
		t.Error("no error")
	}
	if _, err := db.sql.Exec("DROP TABLE settings"); err != nil { // a copy that isn't a whole database of the bot
		t.Fatal(err)
	}
	if err := db.backup(t.Context(), dir, now.AddDate(0, 0, 21)); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("a damaged copy: %v", err)
	}
	if got := names(); !slices.Equal(got, before) {
		t.Errorf("after a failure:\n%s", strings.Join(got, "\n"))
	}
}

func TestDamagedCopy(t *testing.T) {
	db := NewDB(t)
	for i := range uint64(500) {
		db.UpdateEntry(1, i, strings.Repeat("x", 100), nil)
	}
	path := filepath.Join(t.TempDir(), "copy")
	if _, err := db.sql.Exec("VACUUM INTO ?", path); err != nil {
		t.Fatal(err)
	}
	if err := check(t.Context(), path); err != nil {
		t.Fatalf("a good copy: %v", err)
	}
	good, _ := os.ReadFile(path)
	broken := slices.Clone(good)
	copy(broken[8192:16384], make([]byte, 8192))
	for what, content := range map[string][]byte{"a hole": broken, "cut off": good[:len(good)/2], "empty": nil, "something else": []byte(strings.Repeat("hello", 1000))} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if check(t.Context(), path) == nil {
			t.Errorf("%s: no error", what)
		}
	}
}

// A backup that can't be made is only written in the log.
func TestBackupFails(t *testing.T) {
	db := NewDB(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	db.KeepBackups(ctx, filepath.Join(file, "backups"))
	if strings.Count(out.String(), "Couldn't back up the database") != 1 {
		t.Errorf("log: %q", out.String())
	}
	db.SetWarnings(1, 2, 3) // and the bot goes on
	if db.Warnings(1, 2) != 3 {
		t.Error("the database doesn't work anymore")
	}
}
