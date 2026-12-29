package music

import (
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"

	"potatobot/internal/coretest"
)

// How long someone waits for music, through the real yt-dlp and ffmpeg.
// Joining the voice channel isn't included: that needs Discord.
//
// SPEED_TEST=1 go test -tags nolibopusfile -run TestSpeed -v .
func TestSpeed(t *testing.T) {
	if os.Getenv("SPEED_TEST") == "" {
		t.Skip("set SPEED_TEST=1 (needs internet)")
	}
	yt := func(id string) string { return "https://www.youtube.com/watch?v=" + id }
	for _, c := range []struct {
		name    string
		queries []string
	}{
		{"link", []string{yt("dQw4w9WgXcQ"), yt("kJQP7kiw5Fk"), yt("fJ9rUzIMcZQ"), yt("RgKAFK5djSk"), yt("09R8_2nJtjg")}},
		{"search", []string{"rick astley never gonna give you up", "daft punk get lucky", "queen bohemian rhapsody", "toto africa", "a-ha take on me"}},
		{"Spotify", []string{"spotify:track:4PTG3Z6ehGkBFwjybzWkR8", "spotify:track:0VjIjW4GlUZAMYd2vXMi3b", "spotify:track:2Foc5Q5nqNiosCNqttzHof", "spotify:track:2Fxmhks0bxGSBdJ92vM42m"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var took []time.Duration
			for _, q := range c.queries {
				l := newListener(t)
				begin := time.Now()
				l.play(q)
				l.wait(1)
				took = append(took, time.Since(begin))
				l.bot.disconnect(coretest.Guild)
			}
			report(t, took)
		})
	}
	t.Run("skip", func(t *testing.T) {
		var took []time.Duration
		for _, next := range []string{yt("kJQP7kiw5Fk"), yt("fJ9rUzIMcZQ"), "daft punk get lucky", "spotify:track:2Fxmhks0bxGSBdJ92vM42m"} {
			l := newListener(t)
			l.play(yt("dQw4w9WgXcQ"))
			l.play(next)
			l.wait(1)
			time.Sleep(6 * time.Second) // listen for a moment
			begin := time.Now()
			if _, err := l.bot.Skip(coretest.Guild); err != nil {
				t.Fatal(err)
			}
			l.wait(2)
			took = append(took, time.Since(begin))
			l.bot.disconnect(coretest.Guild)
		}
		report(t, took)
	})
	t.Run("next song", func(t *testing.T) { // the silence between two songs; the first one takes 19 seconds
		l := newListener(t)
		l.play(yt("jNQXAC9IVRw"))
		l.play(yt("kJQP7kiw5Fk"))
		l.wait(1)
		var before time.Time
		for {
			n, last := l.heard()
			if n == 2 {
				report(t, []time.Duration{last.Sub(before)})
				return
			}
			before = last
			time.Sleep(2 * time.Millisecond)
		}
	})
}

func report(t *testing.T, took []time.Duration) {
	t.Helper()
	sorted := slices.Sorted(slices.Values(took))
	t.Logf("SPEED %s: median %v of %d: %v", t.Name(), sorted[len(sorted)/2].Round(time.Millisecond), len(took), sorted)
}

// speedListener asks for a frame every 20 ms, like Discord's voice connection.
type speedListener struct {
	t    *testing.T
	bot  *Music
	mu   sync.Mutex
	song *queued
	seen int       // songs heard
	last time.Time // the last frame
}

func newListener(t *testing.T) *speedListener {
	plain, _ := coretest.Discord(t)
	b := New(plain)
	b.Cfg.MusicVolume = 100
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionsAll})
	p := b.player(coretest.Guild, true)
	p.conn, p.channel = fakeConn{}, coretest.Channel
	l := &speedListener{t: t, bot: b}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); b.disconnect(coretest.Guild) })
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			p.mu.Lock()
			var song *queued
			if len(p.queue) > 0 {
				song = p.queue[0]
			}
			p.mu.Unlock()
			if f, _ := p.ProvideOpusFrame(); f != nil {
				l.mu.Lock()
				if song != l.song {
					l.song = song
					l.seen++
				}
				l.last = time.Now()
				l.mu.Unlock()
			}
		}
	}()
	return l
}

func (l *speedListener) play(query string) {
	l.t.Helper()
	if _, err := l.bot.Play(coretest.Guild, coretest.Member, "alice", 0, coretest.Channel, query); err != nil {
		l.t.Fatal(err)
	}
}

func (l *speedListener) heard() (songs int, last time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seen, l.last
}

func (l *speedListener) wait(songs int) {
	l.t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if n, _ := l.heard(); n >= songs {
			return
		}
	}
	l.t.Fatalf("no audio for song %d", songs)
}
