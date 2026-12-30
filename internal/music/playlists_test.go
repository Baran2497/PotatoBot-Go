package music

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

func TestPlaylists(t *testing.T) {
	song := func(i int) *TrackInfo { return track(fmt.Sprint("Song ", i), "X", fmt.Sprintf("https://x.test/%d", i)) }
	found := map[string][]*TrackInfo{}
	var many []*TrackInfo
	for i := range 130 {
		s := song(i)
		s.audio = &audio{url: "https://stream.test/secret", until: time.Now().Add(time.Hour)}
		many = append(many, s)
		found[s.URL] = []*TrackInfo{s}
	}
	found["https://1.1.1.1/list"], found["https://1.1.1.1/two"] = many, many[:2]
	plain, calls := coretest.Discord(t)
	plain.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionsAll})
	b := New(plain)
	b.Use(b.Feature())
	started, stop := b.Fake(coretest.Guild, coretest.Channel, found)
	t.Cleanup(stop)
	p := b.player(coretest.Guild, false)
	run := func(by snowflake.ID, private bool, want, command string, opts ...any) string {
		t.Helper()
		got := coretest.Slash(t, b.Bot, calls, by, command, opts...)
		if !strings.Contains(got, want) || strings.Contains(got, `"flags":64`) != private {
			t.Errorf("/%s %v (private: %v): no %q in\n%s", command, opts, private, want, got)
		}
		return got
	}
	play := func(link string) {
		t.Helper()
		if _, err := b.Play(coretest.Guild, coretest.Member, "alice", coretest.Channel, coretest.Channel, link); err != nil {
			t.Fatal(err)
		}
	}
	const alice, mona = coretest.Member, coretest.Owner

	run(alice, true, "Nothing is playing", "playlist save", "name", "Mix")
	run(alice, true, "no playlists yet", "playlist list")
	play("https://1.1.1.1/list")
	run(alice, true, "Saved **100** song(s) as **My \\\\*Mix**.", "playlist save", "name", "  My   *Mix ")
	if got := run(alice, true, "30 song(s) were left out", "playlist save", "name", "MY *MIX"); !strings.Contains(got, "replaced your old playlist") {
		t.Errorf("replacing: %s", got)
	}
	_, _ = b.Stop(coretest.Guild)
	play("https://1.1.1.1/two")
	run(alice, true, "Saved **2**", "playlist save", "name", "Two")
	run(alice, true, "between 1 and 50", "playlist save", "name", strings.Repeat("ä", 51))
	run(alice, true, "between 1 and 50", "playlist save", "name", " ")
	run(alice, true, "**MY \\\\*MIX** · 100 song(s)\\n**Two** · 2 song(s)", "playlist list")

	// only pages and titles are saved, not where the sound is
	rows := 0
	if err := b.DB.Load("playlists", func(k, v string) {
		rows++
		if strings.Contains(v, "stream.test") || !strings.Contains(v, "https://x.test/1") {
			t.Errorf("saved %s: %.300s", k, v)
		}
	}); err != nil || rows != 2 {
		t.Errorf("%d rows, %v", rows, err)
	}

	// nobody else gets to them, not even the owner
	run(mona, true, "no playlists yet", "playlist list")
	run(mona, true, "don't have a playlist", "playlist play", "name", "Two")
	run(mona, true, "don't have a playlist", "playlist delete", "name", "Two")
	run(mona, true, "don't have a playlist", "playlist play", "name", "00000000000000003-two")
	run(mona, true, "Saved **2**", "playlist save", "name", "Two")
	run(mona, true, "Deleted your playlist", "playlist delete", "name", "two")
	suggest := func(by snowflake.ID, typed string) string {
		raw := fmt.Sprintf(`{"id":"1","type":4,"application_id":"1","token":"x","guild_id":"100000000000000001","channel":{"id":"1","type":0},"member":{"user":{"id":"%d","username":"x"},"roles":[],"permissions":"0"},
			"data":{"id":"1","type":1,"name":"playlist","options":[{"type":1,"name":"play","options":[{"type":3,"name":"name","value":"%s","focused":true}]}]}}`, by, typed)
		i, err := discord.UnmarshalInteraction([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		answer := ""
		coretest.Emit(b.Bot, &events.AutocompleteInteractionCreate{GenericEvent: events.NewGenericEvent(b.Client, 0, 0), AutocompleteInteraction: i.(discord.AutocompleteInteraction),
			Respond: func(_ discord.InteractionResponseType, data discord.InteractionResponseData, _ ...rest.RequestOpt) error {
				j, _ := json.Marshal(data)
				answer = string(j)
				return nil
			}})
		return answer
	}
	if got := suggest(alice, "tw"); !strings.Contains(got, `"Two"`) || strings.Contains(got, "MIX") {
		t.Errorf("suggestions: %s", got)
	}
	if got := suggest(mona, ""); got != `{"choices":[]}` {
		t.Errorf("suggestions for someone else: %s", got)
	}

	// after a restart; the queue limit counts, and only the first songs are loaded
	b.saved = loadPlaylists(b.DB)
	_, _ = b.Stop(coretest.Guild)
	run(alice, false, "Added **100** songs", "playlist play", "name", "my *mix")
	run(alice, false, "Added **100** songs", "playlist play", "name", "my *mix")
	run(alice, false, "the queue is full (200 songs)", "playlist play", "name", "two")
	p.mu.Lock()
	loading := 0
	for _, q := range p.queue {
		if q.stream != nil {
			loading++
		}
		if q.info.RequestedBy != "alice" {
			t.Errorf("requested by %q", q.info.RequestedBy)
		}
	}
	p.mu.Unlock()
	if loading != 1 {
		t.Errorf("%d songs are loading at once", loading)
	}
	_, _ = b.Stop(coretest.Guild)

	// the blacklist: by name before they're queued, and by what they really are
	if _, err := b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchTitle, Title: "Song 0"}); err != nil {
		t.Fatal(err)
	}
	run(alice, false, "Skipped **1** blacklisted", "playlist play", "name", "two")
	if titles(p) != "Song 1" {
		t.Errorf("queue: %s", titles(p))
	}
	_, _ = b.Stop(coretest.Guild)
	if _, err := b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchTitle, Title: "Song 1"}); err != nil {
		t.Fatal(err)
	}
	run(alice, false, "All 2 songs in that list are", "playlist play", "name", "two")

	// a broken song, one that's private now, one that got another name, and a good one
	found["https://x.test/7"][0].Title = "Song 1"
	lookupIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host == "home.test" {
			return []netip.Addr{netip.MustParseAddr("192.168.1.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	found["https://home.test/x"] = []*TrackInfo{track("Home", "X", "https://home.test/x")}
	real := b.startStream
	b.startStream = func(find func(context.Context, bool) (source, error)) *Stream {
		return real(func(ctx context.Context, again bool) (source, error) {
			src, err := find(ctx, again)
			if src.link == "https://x.test/gone" {
				err = errors.New("404")
			}
			return src, err
		})
	}
	before := len(started())
	if _, err := b.saved.save(alice, playlist{Name: "Odd", Songs: []savedSong{{Title: "Gone", Link: "https://x.test/gone"}, {Title: "Home", Link: "https://home.test/x"}, {Title: "Renamed", Link: "https://x.test/7"}, {Title: "Good", Link: "https://x.test/8"}}}); err != nil {
		t.Fatal(err)
	}
	run(alice, false, "Added **4** songs", "playlist play", "name", "odd")
	listen(t, p, "the good song", func() bool { return titles(p) == "Good" && len(started()) > before })
	for _, link := range started()[before:] {
		if link != "https://x.test/8" {
			t.Errorf("played %s", link)
		}
	}
	_, _ = b.Stop(coretest.Guild)

	// a Spotify song is still looked up on YouTube
	play("https://open.spotify.com/track/one")
	run(alice, true, "Saved **1**", "playlist save", "name", "Spotify")
	if s, _ := b.saved.get(alice, "spotify"); len(s.Songs) != 1 || s.Songs[0].Search != "Adele - Hello" || !s.tracks()[0].search || s.Songs[0].Link != "https://open.spotify.com/track/one" {
		t.Errorf("spotify: %+v", s)
	}

	// 20 for each person, and the voice checks of /play
	for i := len(b.saved.of(alice)); i < maxPlaylists; i++ {
		run(alice, true, "Saved", "playlist save", "name", fmt.Sprint("n", i))
	}
	run(alice, true, "You have 20 playlists already", "playlist save", "name", "one more")
	run(alice, true, "It replaced", "playlist save", "name", "n9")
	run(mona, true, "Saved", "playlist save", "name", "mine")
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild})
	run(alice, false, "I need the **Connect** and **Speak**", "playlist play", "name", "odd")

	// if it can't be saved, it says so
	broken, err := storage.Open(t.TempDir() + "/x.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	l := loadPlaylists(broken)
	if _, err := l.save(alice, playlist{Name: "x"}); err == nil || len(l.all) != 0 {
		t.Error("saved in a closed database")
	}
}
