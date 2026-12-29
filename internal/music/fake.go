package music

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
)

// Fake is for tests, also those of other packages: the bot sits in a voice
// channel, and yt-dlp and Spotify are made up. lists has what a lookup finds
// ("ytsearch1:…" or a link). started tells which links were played.
func (b *Music) Fake(guild, channel snowflake.ID, lists map[string][]*TrackInfo) (started func() []string, stop func()) {
	b.Cfg.MusicVolume = 100
	b.songs.ytdlp = func(_ context.Context, target string, limit int) ([]*TrackInfo, error) {
		l, ok := lists[target]
		if !ok {
			return nil, errors.New("not found: " + target)
		}
		var out []*TrackInfo
		for _, x := range l[:min(len(l), limit)] {
			cp := *x
			out = append(out, &cp)
		}
		return out, nil
	}
	b.HTTP = &http.Client{Transport: fakeSpotify{}}
	var mu sync.Mutex
	var links []string
	b.startStream = func(find func(context.Context, bool) (source, error)) *Stream {
		ctx, cancel := context.WithCancel(context.Background())
		s := &Stream{Frames: make(chan Frame, 1), cancel: cancel}
		go func() {
			defer close(s.Frames)
			src, err := find(ctx, false)
			if err != nil {
				s.Err = err
				return
			}
			mu.Lock()
			links = append(links, src.link)
			mu.Unlock()
			for s.send(Frame{Opus: []byte{1}}) {
			}
		}()
		return s
	}
	old := lookupIP
	lookupIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	p := b.player(guild, true)
	p.conn, p.channel = fakeConn{}, channel
	return func() []string {
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), links...)
		}, func() {
			b.disconnect(guild)
			p.idleMu.Lock()
			if p.idle != nil {
				p.idle.Stop()
			}
			p.idleMu.Unlock()
			lookupIP = old
		}
}

// FakeTrack is a song for Fake's lists.
func FakeTrack(title, artist, url string) *TrackInfo {
	t := &TrackInfo{Title: title, URL: url, source: url}
	if artist != "" {
		t.Artist = new(artist)
	}
	return t
}

type fakeConn struct{ voice.Conn }

func (fakeConn) Close(context.Context) {}

type fakeSpotify struct{}

func (fakeSpotify) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	switch r.URL.Path {
	case "/embed/track/one":
		body = `{"name":"Hello","artists":[{"name":"Adele"}],"duration":200000}`
	case "/embed/album/two":
		body = `{"trackList":[{"title":"Hello","subtitle":"Adele","uri":"spotify:track:one"},{"title":"Skyfall","subtitle":"Adele","uri":"spotify:track:sky"}]}`
	}
	page := `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":` + body + `}}}}}</script>`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(page)), Request: r}, nil
}
