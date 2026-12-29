package music

import (
	"fmt"
	"os"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/config"
	"potatobot/internal/core"
	"potatobot/internal/coretest"
)

func TestSkipWhilePaused(t *testing.T) {
	b := New(core.New(&config.Config{MusicVolume: 100}, nil))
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
	b := New(core.New(&config.Config{}, nil))
	album, err := b.Resolve(t.Context(), "https://open.spotify.com/album/6N9PS4QXF1D0OWPk0Sxtb4")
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
		info := &TrackInfo{Title: c.title, Artist: new(c.artist), Duration: new(c.secs), source: c.artist + " - " + c.title, search: true}
		m := b.bestMatch(t.Context(), info)
		if m == nil {
			t.Fatalf("%s: no match", c.title)
		}
		got, err := b.songs.find(t.Context(), m.URL, 1)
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

func TestVoiceChanges(t *testing.T) {
	plain, _ := coretest.Discord(t)
	b := New(plain)
	p := b.player(coretest.Guild, true)
	change := func(who snowflake.ID, before, now snowflake.ID) {
		id := func(c snowflake.ID) *snowflake.ID {
			if c == 0 {
				return nil
			}
			return &c
		}
		b.handleVoiceState(&events.GuildVoiceStateUpdate{
			GenericGuildVoiceState: &events.GenericGuildVoiceState{GenericEvent: events.NewGenericEvent(b.Client, 0, 0),
				VoiceState: discord.VoiceState{GuildID: coretest.Guild, UserID: who, ChannelID: id(now)}},
			OldVoiceState: discord.VoiceState{GuildID: coretest.Guild, UserID: who, ChannelID: id(before)},
		})
	}
	change(coretest.Bot, 0, 10)
	change(coretest.Member, 10, 0)
	if p.channel != 0 || p.idle != nil {
		t.Error("changed something without a connection")
	}
	p.conn, p.channel = fakeConn{}, 10
	change(coretest.Member, 0, 10)
	change(coretest.Member, 10, 10) // muted themselves
	change(coretest.Member, 11, 0)  // left another channel
	if p.idle != nil {
		t.Error("nobody left the bot's channel")
	}
	change(coretest.Bot, 10, 12)
	if b.BotChannel(coretest.Guild) != 12 {
		t.Error("didn't notice it was dragged to another channel")
	}
	change(coretest.Member, 12, 11)
	if p.idle == nil {
		t.Fatal("won't leave when it's alone")
	}
	p.idle.Stop()
	change(coretest.Bot, 12, 0)
	if b.BotChannel(coretest.Guild) != 0 {
		t.Error("not cleaned up after being disconnected")
	}
}
