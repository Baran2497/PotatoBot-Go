// Package storage keeps everything the bot has to remember in one SQLite file.
package storage

// Storage: data/enmap.sqlite. Every table (see Open) is key TEXT PRIMARY KEY, value
// TEXT holding JSON. (The layout comes from the bot's earlier JavaScript version, so
// databases from it still work.) What's read often is also kept in memory, so those
// reads never touch the disk.

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/disgoorg/snowflake/v2"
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

	// Channels locked with /mod lock: whether @everyone's Send Messages there was
	// "allow", "deny" or "" (neither) before.
	Locked map[snowflake.ID]string `json:"locked"`

	ModRoles   []snowflake.ID `json:"modRoles"`   // who may moderate, besides the bot's owner
	LogChannel snowflake.ID   `json:"logChannel"` // where that's logged, 0 = nowhere

	Rewards  []Reward     `json:"rewards"`  // roles for levels, lowest level first
	Greeting *Greeting    `json:"greeting"` // nil = never chosen
	NewRole  snowflake.ID `json:"newRole"`  // for new members, 0 = none
	RoleMenu *RoleMenu    `json:"roleMenu"` // nil = none
}

// Reward is a role people get at a level.
type Reward struct {
	Level int64        `json:"level"`
	Role  snowflake.ID `json:"role"`
}

// Greeting is the message for new members.
type Greeting struct {
	On      bool         `json:"on"`
	Channel snowflake.ID `json:"channel"`
	Text    string       `json:"text"`
}

// RoleMenu is the message where people pick their roles.
type RoleMenu struct {
	Channel snowflake.ID   `json:"channel"`
	Message snowflake.ID   `json:"message"`
	Text    string         `json:"text"`
	Roles   []snowflake.ID `json:"roles"`
}

func defaultSettings() GuildSettings { return GuildSettings{GlobalXPMultiplier: 1} }

type DB struct {
	mu       sync.Mutex
	sql      *sql.DB
	points   map[string]*Entry
	settings map[uint64]GuildSettings
	warnings map[string]int64
}

func Key(guild, user uint64) string { return fmt.Sprintf("%d-%d", guild, user) }

func Open(path string) (*DB, error) {
	// names, ranks and warnings are nothing for other accounts on this computer;
	// SQLite gives its other files the same permissions
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if f, err := os.OpenFile(path, os.O_CREATE, 0o600); err == nil {
		f.Close()
		for _, name := range []string{path, path + "-wal", path + "-shm"} { // from older versions
			_ = os.Chmod(name, 0o600)
		}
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
		"CREATE TABLE IF NOT EXISTS blacklist (key TEXT PRIMARY KEY, value TEXT)",
		"CREATE TABLE IF NOT EXISTS playlists (key TEXT PRIMARY KEY, value TEXT)",
		"CREATE TABLE IF NOT EXISTS modwarnings (key TEXT PRIMARY KEY, value TEXT)",
		"CREATE TABLE IF NOT EXISTS reminders (key TEXT PRIMARY KEY, value TEXT)",
	} {
		if _, err := conn.Exec(q); err != nil {
			return nil, err
		}
	}
	db := &DB{sql: conn, points: map[string]*Entry{}, settings: map[uint64]GuildSettings{}, warnings: map[string]int64{}}

	// after an error, the rest does nothing
	load := func(table string, f func(k, v string)) {
		if err == nil {
			err = db.Load(table, f)
		}
	}
	load("settings", func(k, v string) {
		id, err := strconv.ParseUint(k, 10, 64)
		s := defaultSettings()
		if err == nil && json.Unmarshal([]byte(v), &s) == nil {
			db.settings[id] = s
		}
	})
	var legacy []string
	load("points", func(k, v string) {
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
	})
	load("warnings", func(k, v string) {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			db.warnings[k] = n
		}
	})
	if err != nil {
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

// Load, Get, Put and Delete are for features that keep a table of their own (add its
// name to Open). Keys and values are text, usually JSON. The table's name is
// part of the query, so it must never come from a user.
func (db *DB) Load(table string, f func(k, v string)) error {
	rows, err := db.sql.Query("SELECT key, value FROM " + table)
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

// Get returns "" if there's no such key.
func (db *DB) Get(table, k string) (v string, err error) {
	err = db.sql.QueryRow("SELECT value FROM "+table+" WHERE key = ?", k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func (db *DB) Put(table, k, v string) error {
	_, err := db.sql.Exec("INSERT OR REPLACE INTO "+table+" (key, value) VALUES (?, ?)", k, v)
	return err
}

func (db *DB) Delete(table, k string) error {
	_, err := db.sql.Exec("DELETE FROM "+table+" WHERE key = ?", k)
	return err
}

func (db *DB) write(table, k, v string) {
	if err := db.Put(table, k, v); err != nil {
		log.Printf("DB write to %s failed: %v", table, err)
	}
}

/* ---------- ranks ---------- */

// Entry returns a copy of the user's entry (a fresh one if they have none).
// To change an entry use UpdateEntry.
func (db *DB) Entry(guild, user uint64) *Entry {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.entryLocked(guild, user)
}

func (db *DB) entryLocked(guild, user uint64) *Entry {
	if cur, ok := db.points[Key(guild, user)]; ok {
		e := *cur
		return &e
	}
	return NewEntry(guild, user)
}

// UpdateEntry changes a user's entry (f may be nil, to only refresh their name)
// and saves it, returning a copy. Events run at the same time, so reading and
// saving separately could lose someone's XP. f must not use the DB itself.
func (db *DB) UpdateEntry(guild, user uint64, tag string, f func(*Entry)) *Entry {
	db.mu.Lock()
	defer db.mu.Unlock()
	e := db.entryLocked(guild, user)
	if tag != "" {
		e.UserTag = tag
	}
	if f != nil {
		f(e)
	}
	e.Normalize()
	b, _ := json.Marshal(e)
	k, cp := Key(guild, user), *e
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
	slices.SortFunc(list, func(a, b Entry) int { return byRank(&a, &b) })
	return list
}

func byRank(a, b *Entry) int {
	return cmp.Or(cmp.Compare(b.Level, a.Level), cmp.Compare(b.Points, a.Points),
		cmp.Compare(a.User, b.User)) // a fixed order, or tied members would keep swapping places
}

// RankPosition is their place on the leaderboard (0 = not on it).
func (db *DB) RankPosition(guild, user uint64) int {
	db.mu.Lock()
	defer db.mu.Unlock()
	me := db.points[Key(guild, user)]
	if me == nil {
		return 0
	}
	pos := 1
	for _, e := range db.points {
		if e.Guild == me.Guild && byRank(e, me) < 0 {
			pos++
		}
	}
	return pos
}

// UpdateGuild applies f to every entry in a guild and saves them. Returns how many changed.
func (db *DB) UpdateGuild(guild uint64, f func(*Entry)) int {
	g := strconv.FormatUint(guild, 10)
	db.mu.Lock()
	defer db.mu.Unlock()
	tx, err := db.sql.Begin()
	n := 0
	for k, e := range db.points {
		if e.Guild != g {
			continue
		}
		f(e)
		e.Normalize()
		b, _ := json.Marshal(e)
		if err == nil {
			_, err = tx.Exec("INSERT OR REPLACE INTO points (key, value) VALUES (?, ?)", k, string(b))
		}
		n++
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		log.Printf("DB write to points failed: %v", err)
		if tx != nil {
			_ = tx.Rollback()
		}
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
	s.FilterBlock, s.FilterAllow, s.ModRoles = slices.Clone(s.FilterBlock), slices.Clone(s.FilterAllow), slices.Clone(s.ModRoles)
	s.Rewards = slices.Clone(s.Rewards)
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
	return db.warnings[Key(guild, user)]
}

// AddWarning adds one warning and returns the new count. When it reaches
// limit (0 = no limit) the stored count starts again from 0.
func (db *DB) AddWarning(guild, user uint64, limit int64) int64 {
	db.mu.Lock()
	defer db.mu.Unlock()
	n := db.warnings[Key(guild, user)] + 1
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
	k := Key(guild, user)
	if n == 0 {
		delete(db.warnings, k)
		_ = db.Delete("warnings", k)
		return
	}
	db.warnings[k] = n
	db.write("warnings", k, strconv.FormatInt(n, 10))
}
