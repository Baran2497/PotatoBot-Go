package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/disgoorg/snowflake/v2"
)

// Entries, settings and warnings survive closing and re-opening the database.
func TestDatabasePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "test.sqlite")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	const g, u = 111111111111111111, 222222222222222222
	db.UpdateEntry(g, u, "tester", func(e *Entry) { e.SetLevel(42) })
	db.UpdateEntry(g, 3, "other", func(e *Entry) { e.SetLevel(7) })
	db.SetWarnings(g, u, 2)
	db.UpdateSettings(g, func(s *GuildSettings) { s.FilterBlock = []string{"potato"} })
	db.Close()

	db, err = OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if e := db.Entry(g, u, ""); e.Level != 42 || e.UserTag != "tester" {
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
	db, err := OpenDB(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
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
	if e := db.Entry(1, 2, ""); e.Points != 100 || db.Warnings(1, 2) != 100 {
		t.Errorf("lost updates: %d points, %d warnings", e.Points, db.Warnings(1, 2))
	}
	if n := db.AddWarning(1, 9, 2); n != 1 || db.Warnings(1, 9) != 1 {
		t.Errorf("first warning: %d", n)
	}
	if n := db.AddWarning(1, 9, 2); n != 2 || db.Warnings(1, 9) != 0 {
		t.Errorf("the count must start over at the limit: %d", n)
	}
}

func TestConfig(t *testing.T) {
	t.Setenv("DISCORD_TOKEN", "")
	t.Setenv("PANEL_URL", "")
	c, err := LoadConfig("config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if c.Token != "" || c.Owner() != 0 {
		t.Error("the placeholders must count as not filled in")
	}
	load := func(js string) (*Config, error) {
		p := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(p, []byte(js), 0o600); err != nil {
			t.Fatal(err)
		}
		return LoadConfig(p)
	}
	for _, id := range []string{`"123456789012345678"`, `123456789012345678`} {
		if c, err := load(`{"TOKEN":"x","OWNER_ID":` + id + `}`); err != nil || c.Owner() != 123456789012345678 {
			t.Errorf("OWNER_ID %s: %v", id, err)
		}
	}
	if _, err := load("\ufeff" + `{"TOKEN":"x"}`); err != nil {
		t.Errorf("file saved with a byte order mark: %v", err)
	}
	for _, js := range []string{`{"swear_punishment":"kik"}`, `{"panel_port":0}`, `{`} {
		if _, err := load(js); err == nil {
			t.Errorf("accepted %s", js)
		}
	}
	if _, err := LoadConfig(filepath.Join(t.TempDir(), "config.json")); err == nil || !strings.Contains(err.Error(), "config.example.json") {
		t.Errorf("missing file: %v", err)
	}
}

// If another program has the port, the panel stays off, so no tunnel exposes it.
func TestPanelPortTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	b := NewBot(&Config{PanelBind: "127.0.0.1", PanelPort: port}, nil)
	b.StartPanel()
	if b.PanelRunning() {
		t.Error("the panel claims a port it doesn't have")
	}
	ln.Close()
	b.StartPanel()
	if !b.PanelRunning() {
		t.Fatal("the panel didn't start")
	}
	resp, err := http.Get("http://" + b.panelAddr + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a login: %d", resp.StatusCode)
	}
}

func TestSkipWhilePaused(t *testing.T) {
	b := NewBot(&Config{MusicVolume: 100}, nil)
	p := b.player(1, true)
	p.queue = []*queued{{info: &TrackInfo{Title: "song"}}}
	if _, err := b.Pause(1); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Skip(1); err != nil {
		t.Fatal(err)
	}
	if p.paused {
		t.Error("the next song would start paused")
	}
	p.idle.Stop()
}

// Channels lockdown couldn't touch must not stop it from being lifted.
func TestLockdownKeepsOnlyChangedChannels(t *testing.T) {
	all := map[string]SavedChannel{"done": {}, "partly": {}, "no-access": {}}
	kept := onlyChanged(all, map[string]int{"done": 2, "partly": 1})
	_, done := kept["done"]
	_, partly := kept["partly"]
	if len(kept) != 2 || !done || !partly {
		t.Errorf("kept %v", kept)
	}
}

func TestPrivateLinksRefused(t *testing.T) {
	for _, l := range []string{"http://127.0.0.1:8080/", "http://[::1]/", "http://192.168.1.1/", "http://169.254.169.254/latest", "http://0.0.0.0/", "http://"} {
		if checkLink(l) == nil {
			t.Errorf("allowed %s", l)
		}
	}
	if err := checkLink("https://1.1.1.1/"); err != nil {
		t.Errorf("public address refused: %v", err)
	}
	if isLink("httpster song") {
		t.Error("a song name isn't a link")
	}
}

func TestPanelLinks(t *testing.T) {
	b := NewBot(&Config{PanelPort: 8080}, nil)
	b.panelSecret = make([]byte, 32)
	link := b.PanelLink(snowflake.ID(1), snowflake.ID(2))
	tok := strings.SplitN(link, "#t=", 2)[1]
	req := func(tok string) *http.Request {
		r, _ := http.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		return r
	}
	a, err := b.verify(req(tok))
	if err != nil || a.guild != 1 || a.user != 2 {
		t.Fatalf("valid link refused: %v", err)
	}
	if _, err := b.verify(req(strings.Replace(tok, "1.2.", "1.3.", 1))); err == nil {
		t.Fatal("forged link accepted")
	}
	payload := "1.2.1"
	if _, err := b.verify(req(payload + "." + b.sign(payload))); err == nil {
		t.Fatal("expired link accepted")
	}
}

func TestSpotifyLinksAndTitles(t *testing.T) {
	for in, want := range map[string]string{
		"https://open.spotify.com/track/abc?si=1":    "track/abc",
		"https://open.spotify.com/intl-de/album/xyz": "album/xyz",
		"spotify:playlist:p1":                        "playlist/p1",
	} {
		k, id, ok := spotifyRef(in)
		if !ok || k+"/"+id != want {
			t.Errorf("%s -> %s/%s", in, k, id)
		}
	}
	if _, _, ok := spotifyRef("https://open.spotify.com/artist/a"); ok {
		t.Error("artist links aren't playable")
	}
	if coreTitle("Bohemian Rhapsody - Remastered 2011") != "bohemian rhapsody" || coreTitle("Stay (feat. Justin Bieber)") != "stay" {
		t.Error("coreTitle")
	}
}

// NET_TEST=1 go test -tags nolibopusfile -run TestSpotifyMatching -v
func TestSpotifyMatching(t *testing.T) {
	if os.Getenv("NET_TEST") == "" {
		t.Skip("set NET_TEST=1 (needs internet)")
	}
	b := NewBot(&Config{}, nil)
	album, err := b.Resolve("https://open.spotify.com/album/6N9PS4QXF1D0OWPk0Sxtb4", "t")
	if err != nil || len(album) < 5 {
		t.Fatalf("album: %v", err)
	}
	t.Logf("Spotify album -> %d tracks, first %q", len(album), album[0].Title)
	for _, c := range []struct {
		artist, title string
		secs          uint64
	}{
		{"Rick Astley", "Never Gonna Give You Up", 213}, {"The Weeknd", "Blinding Lights", 200},
		{"Daft Punk", "Get Lucky", 248}, {"Queen", "Bohemian Rhapsody - Remastered 2011", 354},
		{"Billie Eilish", "bad guy", 194},
	} {
		info := &TrackInfo{Title: c.title, Artist: ptr(c.artist), Duration: ptr(c.secs), source: c.artist + " - " + c.title, search: true}
		u := bestMatch(info)
		got, err := ytdlp(u, 1, "")
		if err != nil || len(got) == 0 {
			t.Fatalf("%s: %v", c.title, err)
		}
		p := got[0]
		who := ""
		if p.Artist != nil {
			who = *p.Artist
		}
		t.Logf("%s - %s (%ds) -> %q by %q, %vs", c.artist, c.title, c.secs, p.Title, who, fmt.Sprint(*p.Duration))
		d := int64(*p.Duration) - int64(c.secs)
		if d < -8 || d > 8 {
			t.Errorf("%s: length doesn't match", c.title)
		}
	}
}
