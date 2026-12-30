package storage

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/disgoorg/snowflake/v2"
)

// Entries, settings and warnings survive closing and re-opening the database.
func TestDatabasePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.sqlite")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const g, u = 111111111111111111, 222222222222222222
	db.UpdateEntry(g, u, "tester", func(e *Entry) { e.SetLevel(42) })
	db.UpdateEntry(g, 3, "other", func(e *Entry) { e.SetLevel(7) })
	db.SetWarnings(g, u, 2)
	db.UpdateSettings(g, func(s *GuildSettings) { s.FilterBlock = []string{"potato"} })
	if runtime.GOOS != "windows" { // it has members' names in it
		for file, want := range map[string]os.FileMode{path: 0o600, path + "-wal": 0o600, filepath.Dir(path): 0o700} {
			if info, err := os.Stat(file); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s can be read by others: %v %v", filepath.Base(file), info.Mode(), err)
			}
		}
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if e := db.Entry(g, u); e.Level != 42 || e.UserTag != "tester" {
		t.Errorf("entry: %+v", e)
	}
	if top := db.SortedGuild(g); len(top) != 2 || top[0].Level != 42 || db.RankPosition(g, 3) != 2 {
		t.Errorf("ranking: %+v", top)
	}
	if db.Warnings(g, u) != 2 || len(db.Settings(g).FilterBlock) != 1 {
		t.Error("warnings or settings not saved")
	}
}

// Discord events run at the same time: no XP or warning may get lost.
func TestConcurrentUpdates(t *testing.T) {
	db := NewDB(t)
	var wg sync.WaitGroup
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			db.UpdateEntry(1, 2, "", func(e *Entry) { e.AddPoints(1) })
			db.AddWarning(1, 2, 0)
		}()
	}
	wg.Wait()
	if e := db.Entry(1, 2); e.Points != 100 || db.Warnings(1, 2) != 100 {
		t.Errorf("lost updates: %d points, %d warnings", e.Points, db.Warnings(1, 2))
	}
	if n := db.AddWarning(1, 9, 2); n != 1 || db.Warnings(1, 9) != 1 {
		t.Errorf("first warning: %d", n)
	}
	if n := db.AddWarning(1, 9, 2); n != 2 || db.Warnings(1, 9) != 0 {
		t.Errorf("the count must start over at the limit: %d", n)
	}
}

// Databases from the earlier JavaScript bots must keep working.
func TestOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO points VALUES ('11', '{"setglobalxpcounter":2.5}')`,
		`INSERT INTO points VALUES ('12', '{"something":1}')`,
		`INSERT INTO points VALUES ('11-5', '{"user":"5","usertag":"a#1","xpcounter":"1.5","guild":"11","points":69.0,"level":"7"}')`,
		`INSERT INTO points VALUES ('11-6', 'broken')`,
		`INSERT INTO settings VALUES ('11', '{"filterBlock":["potato"]}')`,
		`INSERT INTO settings VALUES ('x', '{}')`,
		`INSERT INTO warnings VALUES ('11-5', ' 2 ')`,
		`INSERT INTO warnings VALUES ('11-6', 'x')`,
	} {
		if _, err := db.sql.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // the second time, the old setting has moved to the settings
		db.Close()
		if db, err = Open(path); err != nil {
			t.Fatal(err)
		}
		if s := db.Settings(11); s.GlobalXPMultiplier != 2.5 || len(s.FilterBlock) != 1 {
			t.Errorf("settings: %+v", s)
		}
		if s := db.Settings(99); s.GlobalXPMultiplier != 1 {
			t.Errorf("a new server: %+v", s)
		}
		if e := db.Entry(11, 5); e.Level != 7 || e.Points != 69 || e.XPCounter != 1.5 || e.UserTag != "a#1" {
			t.Errorf("entry: %+v", e)
		}
		if db.Warnings(11, 5) != 2 || db.Warnings(11, 6) != 0 || len(db.points) != 1 {
			t.Errorf("warnings %d, %d, entries %d", db.Warnings(11, 5), db.Warnings(11, 6), len(db.points))
		}
	}
	db.Close()
}

// A database from before moderator roles opens as it is, with nobody chosen.
func TestSettingsBeforeModerators(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec(`INSERT INTO settings VALUES ('11', '{"globalXpMultiplier":2,"filterBlock":["potato"],"filterAllow":null,"lockdown":{"rolePerms":"5","channels":{"7":{"everyone":null,"members":{"8":{"allow":"1","deny":"2","type":1}}}}}}')`); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		db.Close()
		if db, err = Open(path); err != nil {
			t.Fatal(err)
		}
		s := db.Settings(11)
		if s.GlobalXPMultiplier != 2 || len(s.FilterBlock) != 1 || s.Lockdown == nil || s.Lockdown.Channels["7"].Members["8"].Deny != "2" {
			t.Errorf("settings: %+v", s)
		}
		if len(s.ModRoles) != i || s.LogChannel != snowflake.ID(i) { // the second time there's one
			t.Errorf("moderators: %+v", s)
		}
		db.UpdateSettings(11, func(s *GuildSettings) { s.ModRoles, s.LogChannel = []snowflake.ID{600000000000000001}, 1 })
	}
	db.Close()
}

func TestLeaderboardOrder(t *testing.T) {
	db := NewDB(t)
	add := func(guild, user uint64, level, points int64) {
		db.UpdateEntry(guild, user, "", func(e *Entry) { e.SetLevel(level); e.AddPoints(points) })
	}
	add(1, 30, 2, 5)
	add(1, 20, 2, 9)
	add(1, 11, 2, 5)
	add(1, 40, 3, 0)
	add(2, 50, 99, 0) // another server
	var order []string
	for i, e := range db.SortedGuild(1) {
		order = append(order, e.User)
		if u, _ := strconv.ParseUint(e.User, 10, 64); db.RankPosition(1, u) != i+1 {
			t.Errorf("%s is at %d, want %d", e.User, db.RankPosition(1, u), i+1)
		}
	}
	if got := strings.Join(order, " "); got != "40 20 11 30" {
		t.Errorf("order: %s", got)
	}
	if db.RankPosition(1, 50) != 0 || db.RankPosition(3, 1) != 0 {
		t.Error("someone who isn't on it has a position")
	}
	if n := db.UpdateGuild(1, func(e *Entry) { e.Reset() }); n != 4 || db.Entry(1, 40).Level != 1 || db.Entry(2, 50).Level != 99 {
		t.Errorf("reset %d", n)
	}

	// a failed save must be in the log
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	db.Close()
	db.UpdateGuild(1, func(e *Entry) { e.Reset() })
	if !strings.Contains(out.String(), "DB write to points failed") {
		t.Errorf("log: %q", out.String())
	}
}

func NewDB(t testing.TB) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}
