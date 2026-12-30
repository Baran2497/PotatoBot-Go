package music

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"potatobot/internal/core"
)

const (
	MaxQueue  = 200
	idleLeave = 3 * time.Minute
)

// TrackInfo is what we know about a song.
type TrackInfo struct {
	Title       string
	Artist      *string
	URL         string
	Duration    *uint64
	Thumbnail   *string
	RequestedBy string
	// where to get the audio: a page yt-dlp can play, or (Spotify) a YouTube search
	source string
	search bool
	// for recognizing blacklisted songs
	siteKey  string // identity from the site's own id (see entryKey)
	altTitle string // the upload's name, if Title is the song's
	partial  bool   // from a list that doesn't tell the title or artist
	saved    bool   // from a playlist someone saved: the link wasn't checked today
	audio    *audio // nil if it isn't known (yet)
}

func (t *TrackInfo) Label() string {
	clean := strings.NewReplacer("[", "", "]", "").Replace(core.Truncate(t.Title, 80))
	return fmt.Sprintf("[%s](%s)", clean, t.URL)
}

/* ================================================================== */
/* Resolving                                                           */
/* ================================================================== */

func strOf(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func entryToInfo(e map[string]any) *TrackInfo {
	u := strOf(e, "webpage_url", "url")
	if !strings.HasPrefix(u, "http") {
		return nil
	}
	t := &TrackInfo{Title: strOf(e, "track", "title"), URL: u, source: u,
		siteKey: entryKey(strOf(e, "ie_key", "extractor_key"), strOf(e, "id"))}
	if alt := strOf(e, "title"); alt != t.Title {
		t.altTitle = alt
	}
	if strings.HasPrefix(strOf(e, "_type"), "url") { // an entry of a list
		t.partial = t.Title == "" || strOf(e, "artist", "uploader", "channel") == ""
	}
	if t.Title == "" {
		t.Title = "Unknown title"
		// SoundCloud lists only have links, but those contain the title
		if song, ok := strings.CutPrefix(linkKey(u), "soundcloud:"); ok {
			if _, name, ok := strings.Cut(song, "/"); ok {
				t.Title = strings.ReplaceAll(name, "-", " ")
			}
		}
	}
	if a := strOf(e, "artist", "uploader", "channel"); a != "" {
		t.Artist = new(a)
	}
	if d, ok := e["duration"].(float64); ok && d > 0 {
		t.Duration = new(uint64(d))
	}
	if th := strOf(e, "thumbnail"); th != "" {
		t.Thumbnail = new(th)
	} else if list, ok := e["thumbnails"].([]any); ok {
		for i := len(list) - 1; i >= 0; i-- {
			if m, ok := list[i].(map[string]any); ok && strOf(m, "url") != "" {
				t.Thumbnail = new(strOf(m, "url"))
				break
			}
		}
	}
	return t
}

// spotifyRef: "https://open.spotify.com/intl-de/album/ID?si=.." or "spotify:track:ID" -> ("album", "ID")
func spotifyRef(q string) (string, string, bool) {
	var parts []string
	if rest, ok := strings.CutPrefix(q, "spotify:"); ok {
		parts = strings.Split(rest, ":")
	} else {
		_, after, ok := strings.Cut(q, "open.spotify.com/")
		if !ok {
			return "", "", false
		}
		after = strings.SplitN(strings.SplitN(after, "?", 2)[0], "#", 2)[0]
		for _, p := range strings.Split(after, "/") {
			if p != "" && !strings.HasPrefix(p, "intl-") {
				parts = append(parts, p)
			}
		}
	}
	if len(parts) < 2 || (parts[0] != "track" && parts[0] != "album" && parts[0] != "playlist") {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// spotify reads song names from Spotify's public embed page (Spotify only
// streams inside its own apps), and the songs are then played from YouTube.
func (b *Music) spotify(kind, id string) ([]*TrackInfo, error) {
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("https://open.spotify.com/embed/%s/%s", kind, id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := b.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("Spotify couldn't find that (is it private?)")
	}
	html, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	const marker = `<script id="__NEXT_DATA__" type="application/json">`
	_, after, ok := strings.Cut(string(html), marker)
	if !ok {
		return nil, errors.New("Spotify page format changed")
	}
	js, _, _ := strings.Cut(after, "</script>")
	var v struct {
		Props struct {
			PageProps struct {
				State struct {
					Data struct {
						Entity map[string]any `json:"entity"`
					} `json:"data"`
				} `json:"state"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		return nil, err
	}
	ent := v.Props.PageProps.State.Data.Entity
	var cover *string
	if ca, ok := ent["coverArt"].(map[string]any); ok {
		if srcs, ok := ca["sources"].([]any); ok && len(srcs) > 0 {
			if m, ok := srcs[len(srcs)-1].(map[string]any); ok && strOf(m, "url") != "" {
				cover = new(strOf(m, "url"))
			}
		}
	}
	song := func(title, artist string, ms float64, trackID string) *TrackInfo {
		search := title
		if artist != "" {
			search = artist + " - " + title
		}
		page := fmt.Sprintf("https://open.spotify.com/%s/%s", kind, id)
		if trackID != "" {
			page = "https://open.spotify.com/track/" + trackID
		}
		t := &TrackInfo{Title: title, URL: page, Thumbnail: cover, source: search, search: true}
		if artist != "" {
			t.Artist = new(artist)
		}
		if ms > 0 {
			t.Duration = new(uint64(ms / 1000))
		}
		return t
	}
	var tracks []*TrackInfo
	list, _ := ent["trackList"].([]any)
	if len(list) > 0 && kind != "track" {
		for _, x := range list {
			m, ok := x.(map[string]any)
			if !ok || strOf(m, "title") == "" {
				continue
			}
			ms, _ := m["duration"].(float64)
			tid := strings.TrimPrefix(strOf(m, "uri"), "spotify:track:")
			tracks = append(tracks, song(strOf(m, "title"), strOf(m, "subtitle"), ms, tid))
			if len(tracks) >= MaxQueue {
				break
			}
		}
	} else {
		title := strOf(ent, "name", "title")
		if title == "" {
			return nil, errors.New("couldn't read that Spotify song")
		}
		artist := strOf(ent, "subtitle")
		if arts, ok := ent["artists"].([]any); ok && len(arts) > 0 {
			if a, ok := arts[0].(map[string]any); ok && strOf(a, "name") != "" {
				artist = strOf(a, "name")
			}
		}
		var ms float64
		if d, ok := ent["duration"].(map[string]any); ok {
			ms, _ = d["totalMilliseconds"].(float64)
		} else if d, ok := ent["duration"].(float64); ok {
			ms = d
		}
		tracks = append(tracks, song(title, artist, ms, id))
	}
	if len(tracks) == 0 {
		return nil, fmt.Errorf("that Spotify %s is empty", kind)
	}
	return tracks, nil
}

// trimLink: people write <https://…> to get no preview in Discord.
func trimLink(q string) string { return strings.Trim(strings.TrimSpace(q), "<>") }

func isLink(q string) bool {
	return strings.HasPrefix(q, "https://") || strings.HasPrefix(q, "http://")
}

var lookupIP = net.DefaultResolver.LookupNetIP // replaced in tests

// checkLink refuses links into the bot's own computer or home network: anyone
// in the server can use /play. The guard refuses them too, also when a website
// redirects there; this gives a clear answer right away.
func checkLink(link string) error {
	u, err := url.Parse(link)
	if err != nil || u.Hostname() == "" {
		return errors.New("that link doesn't look right")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ips, err := lookupIP(ctx, "ip", u.Hostname())
	if err != nil {
		return errors.New("I couldn't find that website")
	}
	if slices.ContainsFunc(ips, privateIP) {
		return errPrivate
	}
	return nil
}

// Resolve turns whatever the user typed into tracks.
func (b *Music) Resolve(ctx context.Context, query string) ([]*TrackInfo, error) {
	q := trimLink(query)
	if q == "" {
		return nil, errors.New("tell me what to play: a link or a song name")
	}
	if kind, id, ok := spotifyRef(q); ok {
		return b.spotify(kind, id)
	}
	target, limit := "ytsearch1:"+q, 1
	if isLink(q) {
		if err := checkLink(q); err != nil {
			return nil, err
		}
		target, limit = q, MaxQueue
	}
	tracks, err := b.songs.find(ctx, target, limit)
	if err != nil {
		return nil, err
	}
	if len(tracks) == 0 {
		return nil, errors.New("I couldn't find anything for that")
	}
	return tracks, nil
}

// Search returns the top YouTube results (for the dashboard).
func (b *Music) Search(ctx context.Context, query string, n int) ([]*TrackInfo, error) {
	return b.songs.find(ctx, fmt.Sprintf("ytsearch%d:%s", n, strings.TrimSpace(query)), n)
}
