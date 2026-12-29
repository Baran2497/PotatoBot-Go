package music

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"

	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

var track = FakeTrack

const rick = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

func TestLinkKeys(t *testing.T) {
	for want, links := range map[string][]string{
		"youtube:dQw4w9WgXcQ": {rick, "http://youtu.be/dQw4w9WgXcQ?t=3", "https://m.youtube.com/watch?list=PL1&v=dQw4w9WgXcQ&index=2",
			"https://music.youtube.com/watch?v=dQw4w9WgXcQ&si=x", "https://YOUTUBE.com/shorts/dQw4w9WgXcQ/", "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
			"https://youtube.com/live/dQw4w9WgXcQ?feature=share", "https://www.youtube.com:443/v/dQw4w9WgXcQ#x"},
		"spotify:abc": {"spotify:track:abc", "https://open.spotify.com/track/abc?si=1", "https://open.spotify.com/intl-de/track/abc", "https://open.spotify.com/embed/track/abc"},
		"soundcloud:forss/flickermood": {"https://soundcloud.com/forss/flickermood", "https://m.soundcloud.com/Forss/Flickermood/?in=forss/sets/soulhack&utm_source=x",
			"https://www.soundcloud.com/forss/flickermood/s-secret"},
		"soundcloud:#293":           {"https://api.soundcloud.com/tracks/293"},
		"url:site.com/song?a=1&b=2": {"https://www.site.com/song/?b=2&a=1&utm_source=x#t", "http://site.com/song?a=1&b=2"},
		"":                          {"", "never gonna", "https://youtube.com/playlist?list=PL1", "https://youtube.com/@rick", "https://open.spotify.com/album/abc", "https://soundcloud.com/forss/sets/soulhack", "https://soundcloud.com/forss", "https://on.soundcloud.com/x"},
	} {
		for _, l := range links {
			if got := linkKey(l); got != want {
				t.Errorf("%s -> %q, want %q", l, got, want)
			}
		}
	}
}

func TestBlacklistMatching(t *testing.T) {
	video := track("Rick Astley - Never Gonna Give You Up (Official Video) (4K Remaster)", "Rick Astley", rick)
	reupload := track("Rick Astley - Never Gonna Give You Up", "Amazing Lyrics", "https://youtu.be/7FwDP17XPlk")
	for _, c := range []struct {
		name  string
		e     BlacklistEntry
		t     *TrackInfo
		block bool
	}{
		{"link", BlacklistEntry{Match: matchLink, Keys: []string{"youtube:dQw4w9WgXcQ"}}, video, true},
		{"link, other upload", BlacklistEntry{Match: matchLink, Keys: []string{"youtube:dQw4w9WgXcQ"}}, reupload, false},
		{"id case matters", BlacklistEntry{Match: matchLink, Keys: []string{"youtube:DQW4W9WGXCQ"}}, video, false},
		{"title, case and spaces", BlacklistEntry{Match: matchTitle, Title: "  NEVER gonna   give you up "}, video, true},
		{"title, whole upload name", BlacklistEntry{Match: matchTitle, Title: "rick astley - never gonna give you up (official video) (4k remaster)"}, video, true},
		{"title is not a keyword", BlacklistEntry{Match: matchTitle, Title: "Never Gonna"}, video, false},
		{"title is not an artist", BlacklistEntry{Match: matchTitle, Title: "Rick Astley"}, video, false},
		{"longer title", BlacklistEntry{Match: matchTitle, Title: "Love"}, track("Love Story", "Taylor Swift", ""), false},
		{"version isn't a title", BlacklistEntry{Match: matchTitle, Title: "Live"}, track("Love Story - Live", "Taylor Swift", ""), false},
		{"remix is another song", BlacklistEntry{Match: matchTitle, Title: "Stay"}, track("Stay (Remix)", "X", ""), false},
		{"featuring", BlacklistEntry{Match: matchTitle, Title: "Stay"}, track("Stay (feat. Justin Bieber)", "X", ""), true},
		{"typography", BlacklistEntry{Match: matchTitle, Title: "Don't Stop"}, track("Ｄon’t\u200b Stop", "X", ""), true},
		{"Turkish i", BlacklistEntry{Match: matchTitle, Title: "kırmızı"}, track("KIRMIZI", "X", ""), true},
		{"title and artist", BlacklistEntry{Match: matchTitleBy, Title: "Never gonna give you up", Artist: "rick astley"}, video, true},
		{"title and artist, re-upload", BlacklistEntry{Match: matchTitleBy, Title: "Never gonna give you up", Artist: "rick astley"}, reupload, true},
		{"title and artist, VEVO", BlacklistEntry{Match: matchTitleBy, Title: "Hello", Artist: "Adele"}, track("Hello", "AdeleVEVO", ""), true},
		{"title and artist, Topic", BlacklistEntry{Match: matchTitleBy, Title: "Hello", Artist: "Adele"}, track("Hello", "Adele - Topic", ""), true},
		{"one of several artists", BlacklistEntry{Match: matchTitleBy, Title: "Get Lucky", Artist: "Daft Punk"}, track("Get Lucky", "Daft Punk, Pharrell Williams", ""), true},
		{"same title, other artist", BlacklistEntry{Match: matchTitleBy, Title: "Hello", Artist: "Adele"}, track("Hello", "Lionel Richie", ""), false},
		{"keyword", BlacklistEntry{Match: matchKeyword, Title: "gonna GIVE"}, video, true},
		{"keyword in the artist", BlacklistEntry{Match: matchKeyword, Title: "astley"}, video, true},
		{"keyword, part of a word", BlacklistEntry{Match: matchKeyword, Title: "ass"}, track("Classic Bass", "X", ""), false},
		// songs named like something uploads add to a title
		{"version word as a title", BlacklistEntry{Match: matchTitleBy, Title: "Radio", Artist: "Rammstein"}, track("Rammstein - Radio (Official Video)", "Rammstein Official", ""), true},
		{"version word, re-upload", BlacklistEntry{Match: matchTitleBy, Title: "Radio", Artist: "Rammstein"}, track("Rammstein – Radio", "Some Fan", ""), true},
		{"year as a title", BlacklistEntry{Match: matchTitleBy, Title: "1979", Artist: "The Smashing Pumpkins"}, track("The Smashing Pumpkins - 1979 (Official Music Video)", "SmashingPumpkinsVEVO", ""), true},
		{"noise word as a title", BlacklistEntry{Match: matchTitleBy, Title: "Music", Artist: "Madonna"}, track("Madonna - Music (Official Video)", "Madonna", ""), true},
		{"version word, other artist", BlacklistEntry{Match: matchTitleBy, Title: "Radio", Artist: "Rammstein"}, track("Lana Del Rey - Radio", "Lana Del Rey", ""), false},
		{"version word, other song", BlacklistEntry{Match: matchTitleBy, Title: "Radio", Artist: "Rammstein"}, track("Rammstein - Live", "Rammstein Official", ""), false},
		{"another song's radio version", BlacklistEntry{Match: matchTitleBy, Title: "Radio", Artist: "Rammstein"}, track("Sonne - Radio", "Rammstein Official", ""), false},
		{"version of a title alone", BlacklistEntry{Match: matchTitle, Title: "Radio"}, track("Sonne - Radio", "Rammstein", ""), false},
		{"another year", BlacklistEntry{Match: matchTitleBy, Title: "1979", Artist: "The Smashing Pumpkins"}, track("The Smashing Pumpkins - Today (1979)", "SmashingPumpkinsVEVO", ""), false},
		{"year after a title", BlacklistEntry{Match: matchTitleBy, Title: "Song", Artist: "X"}, track("Song - 2011", "X", ""), true},
		{"year after artist and title", BlacklistEntry{Match: matchTitleBy, Title: "Song", Artist: "X"}, track("X - Song - 2011", "Fan", ""), true},
		// entries typed in with the same additions
		{"entry with an addition", BlacklistEntry{Match: matchTitle, Title: "Hello (Official Video)"}, track("Adele - Hello (Official Video)", "AdeleVEVO", ""), true},
		{"entry with an addition, plain title", BlacklistEntry{Match: matchTitle, Title: "Hello (Official Video)"}, track("Hello", "Adele", ""), true},
		{"entry with featuring", BlacklistEntry{Match: matchTitleBy, Title: "Stay (feat. Justin Bieber)", Artist: "The Kid LAROI"}, track("The Kid LAROI - Stay", "Fan", ""), true},
		{"entry with an addition, longer title", BlacklistEntry{Match: matchTitle, Title: "Hello (Official Video)"}, track("Hello World", "X", ""), false},
		{"entry with an addition, other artist", BlacklistEntry{Match: matchTitleBy, Title: "Hello (Official Video)", Artist: "Adele"}, track("Hello", "Lionel Richie", ""), false},
		{"entry for a remix", BlacklistEntry{Match: matchTitle, Title: "Stay (Remix)"}, track("Stay", "X", ""), false},
		{"entry with artist and year title", BlacklistEntry{Match: matchTitle, Title: "The Smashing Pumpkins - 1979"}, track("The Smashing Pumpkins", "X", ""), false},
		{"keyword without spaces", BlacklistEntry{Match: matchKeyword, Title: "千本桜"}, track("初音ミク千本桜カバー", "X", ""), true},
	} {
		if got := newBlacklist([]BlacklistEntry{c.e}).Blocks(c.t); got != c.block {
			t.Errorf("%s: blocked = %v", c.name, got)
		}
	}
	var none *Blacklist
	if none.Blocks(video) || none.blocksRequest(rick) {
		t.Error("no blacklist must block nothing")
	}
}

func TestSongNames(t *testing.T) {
	for _, c := range [][4]string{
		{"Rick Astley - Never Gonna Give You Up (Official Video) (4K Remaster)", "RickAstleyVEVO", "Never Gonna Give You Up", "Rick Astley"},
		{"Bohemian Rhapsody - Remastered 2011", "Queen - Topic", "Bohemian Rhapsody", "Queen"},
		{"Love Story - Live", "Taylor Swift", "Love Story - Live", "Taylor Swift"},
		{"Flickermood", "Forss", "Flickermood", "Forss"},
		{"The Smashing Pumpkins - 1979 (Official Music Video)", "SmashingPumpkinsVEVO", "1979", "The Smashing Pumpkins"},
		{"Madonna - Music (Official Video)", "Madonna", "Music", "Madonna"},
		{"Song - 2011", "X", "Song", "X"},
	} {
		if s, a := track(c[0], c[1], "").song(); s != c[2] || a != c[3] {
			t.Errorf("%q -> %q by %q", c[0], s, a)
		}
	}
}

func TestBlacklistStorage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// a database from before the blacklist existed
	db.UpdateEntry(1, 5, "old", func(e *storage.Entry) { e.SetLevel(9) })
	db.Close()
	raw, err := sql.Open("sqlite", path)
	if err == nil {
		_, err = raw.Exec("DROP TABLE blacklist")
	}
	if err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if db, err = storage.Open(path); err != nil {
		t.Fatal(err)
	}
	if db.Entry(1, 5).Level != 9 {
		t.Error("old data lost")
	}
	add := func(g uint64, e BlacklistEntry) error { _, err := loadBlacklists(db).add(g, e); return err }
	song := BlacklistEntry{Match: matchTitleBy, Title: "Hello", Artist: "Adele", Reason: "tired of it"}
	link := BlacklistEntry{Match: matchLink, Title: "x", Keys: []string{"youtube:a", "spotify:b"}}
	if err := errors.Join(add(1, song), add(1, link), add(1, BlacklistEntry{Match: matchTitle, Title: "Hello"}), add(2, song)); err != nil {
		t.Fatal(err)
	}
	for _, dup := range []BlacklistEntry{{Match: matchTitleBy, Title: " HELLO", Artist: "adele"}, {Match: matchLink, Title: "y", Keys: []string{"spotify:b"}}, {Match: matchTitle, Title: "hello"}, {Match: matchTitle, Title: "Hello (Official Video)"}, {Match: matchTitleBy, Title: "Hello (Lyrics)", Artist: "Adele"}} {
		if add(1, dup) == nil {
			t.Errorf("duplicate added: %+v", dup)
		}
	}
	db.Close()
	if db, err = storage.Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lists := loadBlacklists(db)
	l := lists.of(1)
	if len(l.entries) != 3 || !l.Blocks(track("Hello", "Adele", "")) || l.entries[0].Added.IsZero() {
		t.Fatalf("not saved: %+v", l)
	}
	for _, e := range l.entries {
		if e.Match != matchLink {
			if _, err := lists.remove(1, e.ID); err != nil {
				t.Error(err)
			}
		}
		if _, err := lists.remove(2, e.ID); err == nil {
			t.Error("removed another server's entry")
		}
	}
	if lists.of(1).Blocks(track("Hello", "Adele", "")) || !lists.of(2).Blocks(track("Hello", "Adele", "")) || lists.of(3).Blocks(track("Hello", "Adele", "")) {
		t.Error("servers aren't separate")
	}
}

/* ---------------- the player ---------------- */

// fakeMusic is a bot in a voice channel, with a made-up yt-dlp and Spotify.
func fakeMusic(t *testing.T, lists map[string][]*TrackInfo) (*Music, *Player, func() []string) {
	t.Helper()
	plain, _ := coretest.Discord(t)
	plain.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionsAll})
	b := New(plain)
	started, stop := b.Fake(coretest.Guild, coretest.Channel, lists)
	t.Cleanup(stop)
	return b, b.player(coretest.Guild, false), started
}

func titles(p *Player) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, q := range p.queue {
		out = append(out, q.info.Title)
	}
	return strings.Join(out, ",")
}

// listen plays until done says so.
func listen(t *testing.T, p *Player, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: never happened (queue: %s)", what, titles(p))
		}
		_, _ = p.ProvideOpusFrame()
	}
}

func TestBlacklistedRequests(t *testing.T) {
	yt := func(id string) string { return "https://www.youtube.com/watch?v=" + id }
	a, c, bad := track("A", "X", yt("aaaaaaaaaaa")), track("C", "X", yt("ccccccccccc")), track("Bad Song (Official Video)", "Meanie", yt("bbbbbbbbbbb"))
	list := "https://www.youtube.com/watch?v=bbbbbbbbbbb&list=PL1"
	b, p, started := fakeMusic(t, map[string][]*TrackInfo{
		"ytsearch1:bad song meanie": {bad}, "ytsearch1:something nice": {a}, "https://youtu.be/ccccccccccc": {c},
		list: {bad, a, c}, "https://www.youtube.com/playlist?list=PL2": {bad, bad},
		"https://on.soundcloud.com/short": {track("Hidden", "Y", "https://soundcloud.com/y/hidden")},
	})
	for _, r := range []BlacklistRequest{{Match: matchTitleBy, Title: "Bad Song", Artist: "Meanie"},
		{Match: matchLink, Link: "https://soundcloud.com/y/hidden", Title: "Hidden"}, {Match: matchLink, Link: "spotify:track:one", Title: "Hello"}} {
		if _, err := b.BlacklistSong(coretest.Guild, r); err != nil {
			t.Fatal(err)
		}
	}
	play := func(q string) (string, error) { return b.Play(coretest.Guild, coretest.Member, "alice", 0, 0, q) }
	for _, q := range []string{"bad song meanie", "Meanie - Bad Song", "https://on.soundcloud.com/short", "https://open.spotify.com/intl-de/track/one?si=x",
		"https://www.youtube.com/playlist?list=PL2"} {
		if _, err := play(q); !errors.Is(err, errBlacklisted) || !strings.HasPrefix(err.Error(), "🚫 This song has been blacklisted on this server.") {
			t.Errorf("%s: %v", q, err)
		}
	}
	if titles(p) != "" || len(started()) != 0 {
		t.Errorf("queued %q, downloaded %v", titles(p), started())
	}
	msg, err := play(list)
	if err != nil || titles(p) != "A,C" || !strings.Contains(msg, "**2** songs") || !strings.Contains(msg, "Skipped **1** blacklisted") {
		t.Errorf("playlist: %q %v, queue %s", msg, err, titles(p))
	}
	if msg, err = play("https://open.spotify.com/album/two"); err != nil || titles(p) != "A,C,Skyfall" || !strings.Contains(msg, "Skipped **1**") {
		t.Errorf("album: %q %v, queue %s", msg, err, titles(p))
	}
	for _, q := range []string{"something nice", "https://youtu.be/ccccccccccc"} {
		if _, err = play(q); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	// another server isn't affected
	if len(b.allowed(coretest.Other, []*TrackInfo{bad})) != 1 {
		t.Error("blocked in another server")
	}
}

func TestBlacklistWhilePlaying(t *testing.T) {
	yt := func(id string) string { return "https://www.youtube.com/watch?v=" + id }
	b, p, _ := fakeMusic(t, map[string][]*TrackInfo{})
	song := func(title string) *queued {
		return &queued{info: track(title, "X", yt((title + "___________")[:11]))}
	}
	p.queue = []*queued{song("one"), song("two"), song("one"), song("three")}
	p.queue[0].info.Duration = new(uint64(26)) // the next one preloads after 6 s
	listen(t, p, "preload", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.queue[1].stream != nil })
	first, second := p.queue[0].stream, p.queue[1].stream

	msg, err := b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchTitle, Title: "TWO"})
	if err != nil || titles(p) != "one,one,three" || !second.isStopped() || first.isStopped() || !strings.Contains(msg, "Removed 1 from the queue") {
		t.Errorf("preloaded song: %q %v, queue %s", msg, err, titles(p))
	}
	msg, err = b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchLink, Link: "youtu.be/one________", Title: "one"})
	if err != nil || titles(p) != "three" || !first.isStopped() || !strings.Contains(msg, "Skipped the current song and removed 1") {
		t.Errorf("current song: %q %v, queue %s", msg, err, titles(p))
	}
	listen(t, p, "next song", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.queue[0].frames > 0 })
	if _, err := b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchKeyword, Title: "three"}); err != nil || titles(p) != "" {
		t.Errorf("last song: %v, queue %s", err, titles(p))
	}
}

// Spotify songs are checked again once we know which YouTube upload would play,
// and songs from lists without titles once we know their title.
func TestBlacklistChecksWhatReallyPlays(t *testing.T) {
	upload := track("Adele - Hello (Official Audio)", "Adele", "https://www.youtube.com/watch?v=hellohello1")
	hidden := track("city ports", "", "https://soundcloud.com/forss/city-ports")
	hidden.partial = true
	b, p, started := fakeMusic(t, map[string][]*TrackInfo{
		"ytsearch5:Adele - Hello": {upload}, "ytsearch5:Adele - Skyfall": {track("Skyfall", "Adele", "https://www.youtube.com/watch?v=skyfallsky1")},
		hidden.URL: {track("Real Name", "Forss", hidden.URL)},
	})
	for _, r := range []BlacklistRequest{{Match: matchLink, Link: "hellohello1", Title: "x"}, {Match: matchTitle, Title: "Real Name"}} {
		if _, err := b.BlacklistSong(coretest.Guild, r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Play(coretest.Guild, coretest.Member, "alice", 0, 0, "https://open.spotify.com/album/two"); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.queue = append([]*queued{{info: hidden}}, p.queue...)
	p.mu.Unlock()
	listen(t, p, "the allowed song", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.queue) == 1 && p.queue[0].frames > 0 })
	if got := fmt.Sprint(started()); titles(p) != "Skyfall" || got != "[https://www.youtube.com/watch?v=skyfallsky1]" {
		t.Errorf("queue %s, downloaded %s", titles(p), got)
	}
	// blocking the upload that's playing for a Spotify song stops it too
	if _, err := b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchLink, Link: "skyfallsky1", Title: "x"}); err != nil || titles(p) != "" {
		t.Errorf("%v, queue %s", err, titles(p))
	}
}

// Adding songs, playing and changing the blacklist at the same time: nothing
// blacklisted may be left over. (Run with -race.)
func TestBlacklistRace(t *testing.T) {
	bad := track("Bad", "X", rick)
	b, p, _ := fakeMusic(t, map[string][]*TrackInfo{"ytsearch1:s": {bad}})
	stop := make(chan struct{})
	var audio, wg sync.WaitGroup
	var queued, refused atomic.Int32
	audio.Add(1)
	go func() {
		defer audio.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = p.ProvideOpusFrame()
			}
		}
	}()
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i) * 200 * time.Microsecond)
			if i == 20 {
				if _, err := b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchTitle, Title: "bad"}); err != nil {
					t.Error(err)
				}
			}
			if _, err := b.Play(coretest.Guild, coretest.Member, "alice", 0, 0, "s"); err == nil {
				queued.Add(1)
			} else if errors.Is(err, errBlacklisted) {
				refused.Add(1)
			} else {
				t.Error(err)
			}
			b.Overview(coretest.Guild)
		}()
	}
	wg.Wait()
	close(stop)
	audio.Wait()
	if titles(p) != "" {
		t.Errorf("left over: %s", titles(p))
	}
	if queued.Load() == 0 || refused.Load() == 0 {
		t.Errorf("not a real test: %d queued, %d refused", queued.Load(), refused.Load())
	}
}

func TestAddingToBlacklist(t *testing.T) {
	b, _, _ := fakeMusic(t, map[string][]*TrackInfo{
		rick: {track("Never Gonna Give You Up", "Rick Astley - Topic", rick)},
		"https://soundcloud.com/forss/sets/soulhack": {track("a", "b", "https://x.y/a"), track("a", "b", "https://x.y/b")},
	})
	add := func(match, link, title, artist string) error {
		_, err := b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: match, Link: link, Title: title, Artist: artist, Reason: "  because "})
		return err
	}
	for _, c := range [][4]string{{matchLink, "dQw4w9WgXcQ"}, {matchLink, "https://open.spotify.com/track/one"}, {matchLink, "https://youtu.be/gonegonegon"}, {matchTitle, "", "T"}, {matchKeyword, "", "ab"}} {
		if err := add(c[0], c[1], c[2], c[3]); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}
	for _, c := range [][4]string{{matchLink, "https://youtu.be/dQw4w9WgXcQ?si=1"}, {matchLink, ""}, {matchLink, "a song name"}, {matchLink, "https://open.spotify.com/album/two"},
		{matchLink, "https://soundcloud.com/forss/sets/soulhack"}, {matchLink, "https://nothing.example/x"}, {matchTitle, "", " "}, {matchTitle, "", rick}, {matchTitleBy, "", "T", " "},
		{matchKeyword, "", "!!!"}, {matchKeyword, "", "a"}, {"everything", "", "T"}} {
		if err := add(c[0], c[1], c[2], c[3]); err == nil {
			t.Errorf("%v: allowed", c)
		}
	}
	e := b.Blacklist(coretest.Guild).entries
	if len(e) != 5 || e[0].Title != "Never Gonna Give You Up" || e[0].Artist != "Rick Astley" || e[0].Platform != "YouTube" || e[0].Reason != "because" ||
		e[1].Title != "Hello" || e[1].Platform != "Spotify" || e[2].Title != "https://www.youtube.com/watch?v=gonegonegon" {
		t.Errorf("%+v", e)
	}
}
