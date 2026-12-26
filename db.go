package main

// Storage: data/enmap.sqlite, with the tables points / settings / warnings, each
// key TEXT PRIMARY KEY, value TEXT holding JSON. (The layout comes from the bot's
// earlier JavaScript version, so databases from it still work.)
// Everything is also kept in memory, so reads never touch the disk.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

type SavedOverwrite struct {
	Allow string `json:"allow"`
	Deny  string `json:"deny"`
	Type  int    `json:"type"` // 0 = role, 1 = member
}

type SavedChannel struct {
	Everyone *SavedOverwrite            `json:"everyone"`
	Members  map[string]*SavedOverwrite `json:"members"`
}

type Lockdown struct {
	RolePerms string                  `json:"rolePerms"`
	Channels  map[string]SavedChannel `json:"channels"`
}

type GuildSettings struct {
	GlobalXPMultiplier float64   `json:"globalXpMultiplier"`
	FilterBlock        []string  `json:"filterBlock"`
	FilterAllow        []string  `json:"filterAllow"`
	Lockdown           *Lockdown `json:"lockdown"`
}

func defaultSettings() GuildSettings { return GuildSettings{GlobalXPMultiplier: 1} }

type DB struct {
	mu       sync.Mutex
	sql      *sql.DB
	points   map[string]*Entry
	settings map[uint64]GuildSettings
	warnings map[string]int64
}

func key(guild, user uint64) string { return fmt.Sprintf("%d-%d", guild, user) }

func OpenDB(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	for _, q := range []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = NORMAL",
		"CREATE TABLE IF NOT EXISTS points (key TEXT PRIMARY KEY, value TEXT)",
		"CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT)",
		"CREATE TABLE IF NOT EXISTS warnings (key TEXT PRIMARY KEY, value TEXT)",
	} {
		if _, err := conn.Exec(q); err != nil {
			return nil, err
		}
	}
	db := &DB{sql: conn, points: map[string]*Entry{}, settings: map[uint64]GuildSettings{}, warnings: map[string]int64{}}

	load := func(table string, f func(k, v string)) error {
		rows, err := conn.Query("SELECT key, value FROM " + table)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				f(k, v)
			}
		}
		return rows.Err()
	}
	if err := load("settings", func(k, v string) {
		id, err := strconv.ParseUint(k, 10, 64)
		s := defaultSettings()
		if err == nil && json.Unmarshal([]byte(v), &s) == nil {
			db.settings[id] = s
		}
	}); err != nil {
		return nil, err
	}
	var legacy []string
	if err := load("points", func(k, v string) {
		if !strings.Contains(k, "-") {
			// the first bot kept the guild XP multiplier in this table
			var old struct {
				M *float64 `json:"setglobalxpcounter"`
			}
			if id, err := strconv.ParseUint(k, 10, 64); err == nil && json.Unmarshal([]byte(v), &old) == nil && old.M != nil {
				s := db.settingsLocked(id)
				s.GlobalXPMultiplier = *old.M
				db.settings[id] = s
				legacy = append(legacy, k)
			}
			return
		}
		var e Entry
		if err := json.Unmarshal([]byte(v), &e); err != nil {
			log.Printf("Skipping unreadable rank entry %s: %v", k, err)
			return
		}
		db.points[k] = &e
	}); err != nil {
		return nil, err
	}
	if err := load("warnings", func(k, v string) {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			db.warnings[k] = n
		}
	}); err != nil {
		return nil, err
	}
	for _, k := range legacy {
		id, _ := strconv.ParseUint(k, 10, 64)
		_, _ = conn.Exec("DELETE FROM points WHERE key = ?", k)
		db.writeSettingsLocked(id, db.settings[id])
	}
	if len(legacy) > 0 {
		log.Printf("Migrated %d legacy guild setting row(s).", len(legacy))
	}
	return db, nil
}

// Close flushes and closes the database.
func (db *DB) Close() {
	db.mu.Lock()
	defer db.mu.Unlock()
	_ = db.sql.Close()
}

func (db *DB) write(table, k, v string) {
	if _, err := db.sql.Exec("INSERT OR REPLACE INTO "+table+" (key, value) VALUES (?, ?)", k, v); err != nil {
		log.Printf("DB write to %s failed: %v", table, err)
	}
}

/* ---------- ranks ---------- */

// Entry returns a copy of the user's entry (a fresh one if they have none).
// To change an entry use UpdateEntry.
func (db *DB) Entry(guild, user uint64, tag string) *Entry {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.entryLocked(guild, user, tag)
}

func (db *DB) entryLocked(guild, user uint64, tag string) *Entry {
	var e Entry
	if cur, ok := db.points[key(guild, user)]; ok {
		e = *cur
	} else {
		e = *NewEntry(guild, user)
	}
	if tag != "" {
		e.UserTag = tag
	}
	return &e
}

// UpdateEntry changes a user's entry (f may be nil, to only refresh their name)
// and saves it, returning a copy. Events run at the same time, so reading and
// saving separately could lose someone's XP. f must not use the DB itself.
func (db *DB) UpdateEntry(guild, user uint64, tag string, f func(*Entry)) *Entry {
	db.mu.Lock()
	defer db.mu.Unlock()
	e := db.entryLocked(guild, user, tag)
	if f != nil {
		f(e)
	}
	e.Normalize()
	b, _ := json.Marshal(e)
	k, cp := key(guild, user), *e
	db.points[k] = &cp
	db.write("points", k, string(b))
	return e
}

// SortedGuild returns every entry of a guild, best first.
func (db *DB) SortedGuild(guild uint64) []Entry {
	g := strconv.FormatUint(guild, 10)
	db.mu.Lock()
	var list []Entry
	for _, e := range db.points {
		if e.Guild == g {
			list = append(list, *e)
		}
	}
	db.mu.Unlock()
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Level != list[j].Level {
			return list[i].Level > list[j].Level
		}
		return list[i].Points > list[j].Points
	})
	return list
}

func (db *DB) RankPosition(guild, user uint64) int {
	u := strconv.FormatUint(user, 10)
	for i, e := range db.SortedGuild(guild) {
		if e.User == u {
			return i + 1
		}
	}
	return 0
}

// UpdateGuild applies f to every entry in a guild and saves them. Returns how many changed.
func (db *DB) UpdateGuild(guild uint64, f func(*Entry)) int {
	g := strconv.FormatUint(guild, 10)
	db.mu.Lock()
	defer db.mu.Unlock()
	tx, _ := db.sql.Begin()
	n := 0
	for k, e := range db.points {
		if e.Guild != g {
			continue
		}
		f(e)
		e.Normalize()
		b, _ := json.Marshal(e)
		if tx != nil {
			_, _ = tx.Exec("INSERT OR REPLACE INTO points (key, value) VALUES (?, ?)", k, string(b))
		}
		n++
	}
	if tx != nil {
		_ = tx.Commit()
	}
	return n
}

/* ---------- settings ---------- */

func (db *DB) settingsLocked(guild uint64) GuildSettings {
	if s, ok := db.settings[guild]; ok {
		return s
	}
	return defaultSettings()
}

func (db *DB) writeSettingsLocked(guild uint64, s GuildSettings) {
	b, _ := json.Marshal(s)
	db.write("settings", strconv.FormatUint(guild, 10), string(b))
}

func (db *DB) Settings(guild uint64) GuildSettings {
	db.mu.Lock()
	defer db.mu.Unlock()
	s := db.settingsLocked(guild)
	s.FilterBlock = append([]string(nil), s.FilterBlock...)
	s.FilterAllow = append([]string(nil), s.FilterAllow...)
	return s
}

func (db *DB) UpdateSettings(guild uint64, f func(*GuildSettings)) {
	db.mu.Lock()
	defer db.mu.Unlock()
	s := db.settingsLocked(guild)
	f(&s)
	db.settings[guild] = s
	db.writeSettingsLocked(guild, s)
}

/* ---------- warnings ---------- */

func (db *DB) Warnings(guild, user uint64) int64 {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.warnings[key(guild, user)]
}

// AddWarning adds one warning and returns the new count. When it reaches
// limit (0 = no limit) the stored count starts again from 0.
func (db *DB) AddWarning(guild, user uint64, limit int64) int64 {
	db.mu.Lock()
	defer db.mu.Unlock()
	n := db.warnings[key(guild, user)] + 1
	if limit > 0 && n >= limit {
		db.setWarningsLocked(guild, user, 0)
	} else {
		db.setWarningsLocked(guild, user, n)
	}
	return n
}

func (db *DB) SetWarnings(guild, user uint64, n int64) {
	db.mu.Lock()
	defer db.mu.Unlock()
	db.setWarningsLocked(guild, user, n)
}

func (db *DB) setWarningsLocked(guild, user uint64, n int64) {
	k := key(guild, user)
	if n == 0 {
		delete(db.warnings, k)
		_, _ = db.sql.Exec("DELETE FROM warnings WHERE key = ?", k)
		return
	}
	db.warnings[k] = n
	db.write("warnings", k, strconv.FormatInt(n, 10))
}
