package music

// Looking songs up with yt-dlp. That takes a second or more and is nearly all
// of the time someone waits for music, so:
//
//   - one call gets a song's details and the address of its sound
//   - answers are remembered, for as long as such an address works
//   - two people asking for the same thing share one call
//   - only a few run at a time, or a busy bot would slow the computer down and
//     get itself blocked by YouTube
//   - a call nobody waits for anymore is stopped

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"potatobot/internal/core"
)

const (
	maxLookups     = 4                // at the same time
	maxRemembered  = 300              // answers
	maxListLength  = 10               // longer lists aren't remembered
	rememberFor    = 30 * time.Minute // at most
	unknownExpiry  = 5 * time.Minute  // SoundCloud's addresses last about six, whatever they say themselves
	lookupTimeout  = 45 * time.Second
	expiryHeadroom = 10 * time.Minute // for pauses, and reconnecting near the end of a song
)

// audio is the address of a song's sound.
type audio struct {
	url     string
	headers map[string]string
	opus    bool // the original packets can go to Discord as they are
	until   time.Time
}

// refused: does the site say no? YouTube does that now and then with an address
// it just gave out, and gives a working one when asked again. (Asking for only
// a few bytes doesn't tell: that's always allowed.)
func (a *audio) refused(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return true
	}
	for k, v := range a.headers {
		req.Header.Set(k, v)
	}
	resp, err := guardedHTTP().Do(req)
	if err != nil {
		return false // not a clear no; playing it will show
	}
	resp.Body.Close() // without reading: only the answer matters
	return resp.StatusCode >= 400
}

// fastArgs: only ask YouTube the way yt-dlp does on computers without a
// JavaScript engine. It gives the same audio in half the time. Skipping more
// (the web page) made songs fail.
var fastArgs = []string{"--extractor-args", "youtube:player_client=visionos;skip=hls,dash"}

type finder struct {
	ytdlp func(ctx context.Context, target string, limit int) ([]*TrackInfo, error) // replaced in tests
	slots chan struct{}
	busy  sync.WaitGroup

	mu     sync.Mutex
	known  map[string]*lookup
	closed bool
}

type lookup struct {
	done    chan struct{} // closed when there's an answer
	tracks  []*TrackInfo
	err     error
	until   time.Time
	waiting int // who's waiting for it
	cancel  context.CancelFunc
}

func newFinder() *finder {
	return &finder{ytdlp: ytdlp, slots: make(chan struct{}, maxLookups), known: map[string]*lookup{}}
}

func lookupKey(target string, limit int) string { return strconv.Itoa(limit) + " " + target }

// find asks about a link or "ytsearchN:words". Of a list it returns the first
// limit songs, without their audio address.
func (f *finder) find(ctx context.Context, target string, limit int) ([]*TrackInfo, error) {
	key := lookupKey(target, limit)
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil, errStopped
	}
	l := f.known[key]
	if l == nil || !l.until.IsZero() && time.Now().After(l.until) {
		l = f.startLocked(key, target, limit)
	}
	l.waiting++
	f.mu.Unlock()

	select {
	case <-l.done:
	case <-ctx.Done():
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	l.waiting--
	select {
	case <-l.done:
	default: // we gave up
		if l.waiting == 0 {
			l.cancel()
			f.forgetLocked(key, l)
		}
		return nil, ctx.Err()
	}
	tracks := make([]*TrackInfo, len(l.tracks)) // copies: everyone adds their own details
	for i, t := range l.tracks {
		cp := *t
		tracks[i] = &cp
	}
	return tracks, l.err
}

func (f *finder) startLocked(key, target string, limit int) *lookup {
	if len(f.known) >= maxRemembered {
		oldest := ""
		for k, l := range f.known {
			if !l.until.IsZero() && (oldest == "" || l.until.Before(f.known[oldest].until)) {
				oldest = k
			}
		}
		delete(f.known, oldest)
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &lookup{done: make(chan struct{}), cancel: cancel}
	f.known[key] = l
	f.busy.Go(func() {
		defer cancel()
		tracks, err := f.run(ctx, target, limit)
		f.mu.Lock()
		defer f.mu.Unlock()
		l.tracks, l.err, l.until = tracks, err, time.Now().Add(rememberFor)
		for _, t := range tracks {
			if t.audio != nil && t.audio.until.Before(l.until) {
				l.until = t.audio.until
			}
		}
		if err != nil || len(tracks) > maxListLength {
			f.forgetLocked(key, l)
		}
		close(l.done)
	})
	return l
}

func (f *finder) run(ctx context.Context, target string, limit int) ([]*TrackInfo, error) {
	select {
	case f.slots <- struct{}{}:
		defer func() { <-f.slots }()
		return f.ytdlp(ctx, target, limit)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (f *finder) forgetLocked(key string, l *lookup) {
	if f.known[key] == l {
		delete(f.known, key)
	}
}

// forget: the address we had doesn't work.
func (f *finder) forget(target string, limit int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := f.known[lookupKey(target, limit)]; l != nil && !l.until.IsZero() {
		f.forgetLocked(lookupKey(target, limit), l)
	}
}

// close stops everything that's running and waits until it's gone.
func (f *finder) close() {
	f.mu.Lock()
	f.closed = true
	for _, l := range f.known {
		l.cancel()
	}
	f.mu.Unlock()
	f.busy.Wait()
}

/* ---------------- yt-dlp ---------------- */

func isYouTube(target string) bool {
	u, err := url.Parse(target)
	return strings.HasPrefix(target, "ytsearch") ||
		err == nil && (strings.HasSuffix("."+u.Hostname(), ".youtube.com") || u.Hostname() == "youtu.be")
}

// ytdlp asks YouTube the fast way first, then yt-dlp's normal way (which is
// also what live streams need).
func ytdlp(ctx context.Context, target string, limit int) ([]*TrackInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	if isYouTube(target) {
		if tracks, err := runYtdlp(ctx, target, limit, fastArgs); err == nil {
			return tracks, nil
		}
	}
	return runYtdlp(ctx, target, limit, nil)
}

// guardArgs sends yt-dlp through the guard.
func guardArgs() []string {
	if g := guardURL(); g != "" {
		return []string{"--proxy", g}
	}
	return nil
}

func runYtdlp(ctx context.Context, target string, limit int, extra []string) ([]*TrackInfo, error) {
	args := append([]string{"-J", "--no-warnings", "-f", ytFormat, "--playlist-end", strconv.Itoa(limit)}, extra...)
	args = append(args, guardArgs()...)
	if !strings.HasPrefix(target, "ytsearch1:") { // lists: only the names, or it would take minutes
		args = append(args, "--flat-playlist")
	}
	cmd := exec.CommandContext(ctx, "yt-dlp", append(args, "--", target)...)
	cmd.Cancel = func() error { return kill(cmd) }
	cmd.WaitDelay = 2 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, errors.New("that took too long to load")
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, exec.ErrNotFound):
		return nil, errors.New("yt-dlp is not installed — run the installer again")
	case err != nil:
		return nil, errors.New(ytdlpError(stderr.String()))
	}
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("yt-dlp's answer makes no sense: %w", err)
	}
	return readTracks(v, limit), nil
}

func ytdlpError(stderr string) string {
	for l := range strings.Lines(stderr) {
		if strings.Contains(l, "ERROR") {
			return core.Truncate(strings.TrimPrefix(strings.TrimSpace(l), "ERROR: "), 200)
		}
	}
	return "I couldn't load that."
}

// readTracks reads yt-dlp's answer: one song or a list.
func readTracks(v map[string]any, limit int) []*TrackInfo {
	entries := []any{v}
	if v["_type"] == "playlist" {
		entries, _ = v["entries"].([]any)
	}
	var tracks []*TrackInfo
	for _, e := range entries {
		m, _ := e.(map[string]any)
		if t := entryToInfo(m); t != nil && len(tracks) < limit {
			t.audio = readAudio(m, time.Now())
			tracks = append(tracks, t)
		}
	}
	return tracks
}

// readAudio: nil if ffmpeg can't open the song by itself, then yt-dlp has to
// download it.
func readAudio(e map[string]any, now time.Time) *audio {
	link := strOf(e, "url")
	switch strOf(e, "protocol") {
	case "http", "https", "m3u8", "m3u8_native":
	default:
		return nil
	}
	if !isLink(link) || strOf(e, "cookies") != "" {
		return nil
	}
	a := &audio{url: link, headers: map[string]string{}, until: now.Add(unknownExpiry),
		opus: strOf(e, "acodec") == "opus" && strOf(e, "ext") == "webm"}
	headers, _ := e["http_headers"].(map[string]any)
	for k := range headers {
		a.headers[k] = strOf(headers, k)
	}
	if u, err := url.Parse(link); err == nil && strings.HasSuffix(u.Hostname(), ".googlevideo.com") {
		if expire, err := strconv.ParseInt(u.Query().Get("expire"), 10, 64); err == nil {
			length, _ := e["duration"].(float64)
			a.until = time.Unix(expire, 0).Add(-time.Duration(length)*time.Second - expiryHeadroom)
		}
	}
	return a
}
