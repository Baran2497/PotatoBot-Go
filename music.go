package main

// Music: resolving links/searches into tracks, the per-server player & queue,
// and feeding Opus frames to Discord.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	"gopkg.in/hraban/opus.v2"
)

const (
	MaxQueue  = 200
	idleLeave = 3 * time.Minute
)

// TrackInfo is what we know about a song (also sent to the web panel).
type TrackInfo struct {
	Title       string  `json:"title"`
	Artist      *string `json:"artist"`
	URL         string  `json:"url"`
	Duration    *uint64 `json:"duration"`
	Thumbnail   *string `json:"thumbnail"`
	RequestedBy string  `json:"requested_by"`
	// where to get the audio: a page yt-dlp can play, or (Spotify) a YouTube search
	source string
	search bool
}

func (t *TrackInfo) Label() string {
	title := []rune(t.Title)
	if len(title) > 80 {
		title = title[:80]
	}
	clean := strings.NewReplacer("[", "", "]", "").Replace(string(title))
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

func ptr[T any](v T) *T { return &v }

func entryToInfo(e map[string]any, by string) *TrackInfo {
	u := strOf(e, "webpage_url", "url")
	if !strings.HasPrefix(u, "http") {
		return nil
	}
	t := &TrackInfo{Title: strOf(e, "track", "title"), URL: u, RequestedBy: by, source: u}
	if t.Title == "" {
		t.Title = "Unknown title"
	}
	if a := strOf(e, "artist", "uploader", "channel"); a != "" {
		t.Artist = ptr(a)
	}
	if d, ok := e["duration"].(float64); ok && d > 0 {
		t.Duration = ptr(uint64(d))
	}
	if th := strOf(e, "thumbnail"); th != "" {
		t.Thumbnail = ptr(th)
	} else if list, ok := e["thumbnails"].([]any); ok {
		for i := len(list) - 1; i >= 0; i-- {
			if m, ok := list[i].(map[string]any); ok && strOf(m, "url") != "" {
				t.Thumbnail = ptr(strOf(m, "url"))
				break
			}
		}
	}
	return t
}

// ytdlp asks yt-dlp about a URL or "ytsearchN:query" (flat, so playlists are fast).
func ytdlp(target string, limit int, by string) ([]*TrackInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "yt-dlp", "-J", "--flat-playlist", "--no-warnings",
		"--playlist-end", fmt.Sprint(limit), "--", target)
	cmd.WaitDelay = 2 * time.Second // on Windows yt-dlp has a child process that can outlive the timeout
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, errors.New("that took too long to load")
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("yt-dlp is not installed — run the installer again")
	}
	if err != nil {
		msg := "I couldn't load that."
		for _, l := range strings.Split(stderr.String(), "\n") {
			if strings.Contains(l, "ERROR") {
				msg = strings.TrimPrefix(l, "ERROR: ")
				break
			}
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, errors.New(msg)
	}
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, err
	}
	var tracks []*TrackInfo
	if v["_type"] == "playlist" {
		entries, _ := v["entries"].([]any)
		for _, e := range entries {
			if m, ok := e.(map[string]any); ok {
				if t := entryToInfo(m, by); t != nil {
					tracks = append(tracks, t)
				}
			}
			if len(tracks) >= limit {
				break
			}
		}
	} else if t := entryToInfo(v, by); t != nil {
		tracks = append(tracks, t)
	}
	return tracks, nil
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
func (b *Bot) spotify(kind, id, by string) ([]*TrackInfo, error) {
	req, _ := newGet(fmt.Sprintf("https://open.spotify.com/embed/%s/%s", kind, id))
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
				cover = ptr(strOf(m, "url"))
			}
		}
	}
	make := func(title, artist string, ms float64, trackID string) *TrackInfo {
		search := title
		if artist != "" {
			search = artist + " - " + title
		}
		page := fmt.Sprintf("https://open.spotify.com/%s/%s", kind, id)
		if trackID != "" {
			page = "https://open.spotify.com/track/" + trackID
		}
		t := &TrackInfo{Title: title, URL: page, Thumbnail: cover, RequestedBy: by, source: search, search: true}
		if artist != "" {
			t.Artist = ptr(artist)
		}
		if ms > 0 {
			t.Duration = ptr(uint64(ms / 1000))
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
			tracks = append(tracks, make(strOf(m, "title"), strOf(m, "subtitle"), ms, tid))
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
		tracks = append(tracks, make(title, artist, ms, id))
	}
	if len(tracks) == 0 {
		return nil, fmt.Errorf("that Spotify %s is empty", kind)
	}
	return tracks, nil
}

func isLink(q string) bool {
	return strings.HasPrefix(q, "https://") || strings.HasPrefix(q, "http://")
}

// checkLink refuses links into the bot's own computer or home network: anyone
// in the server can use /play, and yt-dlp would open them. (It can't see where
// a public site redirects to, so don't rely on it to protect sensitive services.)
func checkLink(link string) error {
	u, err := url.Parse(link)
	if err != nil || u.Hostname() == "" {
		return errors.New("that link doesn't look right")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, u.Hostname())
	if err != nil {
		return errors.New("I couldn't find that website")
	}
	for _, ip := range ips {
		if ip.IP.IsPrivate() || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() || ip.IP.IsUnspecified() || ip.IP.IsMulticast() {
			return errors.New("I can't play links to private addresses")
		}
	}
	return nil
}

// Resolve turns whatever the user typed into tracks.
func (b *Bot) Resolve(query, by string) ([]*TrackInfo, error) {
	q := strings.Trim(strings.TrimSpace(query), "<>")
	if q == "" {
		return nil, errors.New("tell me what to play: a link or a song name")
	}
	if kind, id, ok := spotifyRef(q); ok {
		return b.spotify(kind, id, by)
	}
	var tracks []*TrackInfo
	var err error
	if isLink(q) {
		if err := checkLink(q); err != nil {
			return nil, err
		}
		tracks, err = ytdlp(q, MaxQueue, by)
	} else {
		tracks, err = ytdlp("ytsearch1:"+q, 1, by)
	}
	if err != nil {
		return nil, err
	}
	if len(tracks) == 0 {
		return nil, errors.New("I couldn't find anything for that")
	}
	return tracks, nil
}

// Search returns the top YouTube results (for the web panel).
func Search(query string, n int) ([]*TrackInfo, error) {
	return ytdlp(fmt.Sprintf("ytsearch%d:%s", n, strings.TrimSpace(query)), n, "")
}

/* ---------------- Spotify → YouTube matching ---------------- */

func hasWord(hay, word string) bool {
	if strings.Contains(word, " ") {
		return strings.Contains(hay, word)
	}
	for _, w := range strings.FieldsFunc(hay, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if w == word {
			return true
		}
	}
	return false
}

// coreTitle: "Bohemian Rhapsody - Remastered 2011" / "Song (feat. X)" -> "bohemian rhapsody" / "song"
func coreTitle(t string) string {
	t = strings.ToLower(t)
	t, _, _ = strings.Cut(t, " - ")
	var out strings.Builder
	depth := 0
	for _, c := range t {
		switch {
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth = max(depth-1, 0)
		case depth == 0:
			out.WriteRune(c)
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, strings.ToLower(s))
}

// matchScore: official uploads (artist channel / Topic / VEVO) of the same
// length win; fan re-uploads (usually re-compressed) and other versions lose.
func matchScore(t *TrackInfo, wantTitle, wantArtist string, wantSecs *uint64) int {
	title := strings.ToLower(t.Title)
	want := coreTitle(wantTitle)
	channel := ""
	if t.Artist != nil {
		channel = strings.ToLower(*t.Artist)
	}
	artist, _, _ := strings.Cut(strings.ToLower(wantArtist), ",")
	ch, ar := squash(channel), squash(strings.TrimSpace(artist))
	official := strings.HasSuffix(channel, " - topic") || strings.Contains(channel, "vevo") ||
		(ar != "" && (ch == ar || ch == ar+"official" || ch == "official"+ar))

	score := 0
	if official {
		score += 60
	} else if hasWord(title, "lyrics") || hasWord(title, "lyric") {
		score -= 25
	}
	if strings.Contains(title, "official audio") {
		score += 15
	}
	if want != "" && strings.Contains(title, want) {
		score += 10
	}
	if wantSecs != nil {
		if t.Duration == nil {
			score -= 20 // live stream
		} else {
			diff := int64(*wantSecs) - int64(*t.Duration)
			if diff < 0 {
				diff = -diff
			}
			switch {
			case diff <= 3:
				score += 25
			case diff <= 8:
				score += 15
			case diff <= 20:
			default:
				score -= 40
			}
		}
	}
	for _, other := range []string{"live", "remix", "cover", "sped up", "slowed", "nightcore", "8d", "karaoke",
		"instrumental", "reverb", "acoustic", "1 hour", "loop"} {
		if hasWord(title, other) && !hasWord(want, other) {
			score -= 30
		}
	}
	return score
}

// youtubeMusicSong: YouTube Music's "songs" search returns official studio recordings.
func youtubeMusicSong(query, wantTitle string) string {
	u := "https://music.youtube.com/search?q=" + url.QueryEscape(query) + "#songs"
	results, err := ytdlp(u, 3, "")
	want := coreTitle(wantTitle)
	if err != nil || want == "" {
		return ""
	}
	for _, t := range results {
		if coreTitle(t.Title) == want {
			return t.URL
		}
	}
	for _, t := range results {
		if strings.Contains(coreTitle(t.Title), want) {
			return t.URL
		}
	}
	return ""
}

// bestMatch picks the YouTube upload to play for a Spotify song. Both searches
// run at the same time: an official same-length upload wins, else YouTube
// Music's song, else the best-scoring result.
func bestMatch(t *TrackInfo) string {
	artist := ""
	if t.Artist != nil {
		artist = *t.Artist
	}
	var music string
	var results []*TrackInfo
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); music = youtubeMusicSong(t.source, t.Title) }()
	go func() { defer wg.Done(); results, _ = ytdlp("ytsearch5:"+t.source, 5, "") }()
	wg.Wait()

	var best *TrackInfo
	bestScore := -1 << 30
	for _, r := range results {
		if s := matchScore(r, t.Title, artist, t.Duration); s > bestScore {
			best, bestScore = r, s
		}
	}
	if best != nil && t.Duration != nil && best.Duration != nil {
		diff := int64(*best.Duration) - int64(*t.Duration)
		if diff < 0 {
			diff = -diff
		}
		if diff <= 5 && bestScore >= 60+25 {
			return best.URL
		}
	}
	if music != "" {
		return music
	}
	if best != nil {
		return best.URL
	}
	return "ytsearch1:" + t.source
}

/* ================================================================== */
/* Player                                                              */
/* ================================================================== */

type queued struct {
	info      *TrackInfo
	stream    *Stream
	dec       *opus.Decoder
	frames    int64
	announced bool
}

// Player is one server's music player. Discord's audio sender calls
// ProvideOpusFrame every 20 ms.
type Player struct {
	bot     *Bot
	guild   snowflake.ID
	mu      sync.Mutex
	conn    voice.Conn
	channel snowflake.ID
	queue   []*queued // queue[0] is playing
	volume  float64
	paused  bool
	text    snowflake.ID
	enc     *opus.Encoder
	pcm     []float32
	encBuf  []byte

	connectMu sync.Mutex // one voice connection attempt at a time
	idleMu    sync.Mutex
	idle      *time.Timer
}

func (b *Bot) player(guild snowflake.ID, create bool) *Player {
	b.playersMu.Lock()
	defer b.playersMu.Unlock()
	p := b.players[guild]
	if p == nil && create {
		p = &Player{bot: b, guild: guild, volume: float64(b.Cfg.MusicVolume) / 100,
			pcm: make([]float32, 5760*channels), encBuf: make([]byte, 4000)}
		b.players[guild] = p
	}
	return p
}

func (p *Player) start(q *queued) {
	if q.stream != nil {
		return
	}
	if q.info.search {
		info := q.info
		q.stream = StartStreamWith(func() string { return bestMatch(info) })
	} else {
		q.stream = StartStream(q.info.source)
	}
}

// ProvideOpusFrame implements voice.OpusFrameProvider.
func (p *Player) ProvideOpusFrame() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paused || len(p.queue) == 0 {
		return nil, nil
	}
	cur := p.queue[0]
	p.start(cur)
	select {
	case f, ok := <-cur.stream.Frames:
		if !ok {
			p.finishLocked()
			return nil, nil
		}
		if !cur.announced {
			cur.announced = true
			go p.announceNowPlaying(cur.info)
		}
		cur.frames++
		p.preloadLocked()
		return p.encodeLocked(cur, f), nil
	default:
		return nil, nil // still buffering
	}
}

func (p *Player) Close() {}

// encodeLocked: original Opus packet at 100% volume (no loss); otherwise
// decode → volume → encode once at 510 kbps.
func (p *Player) encodeLocked(q *queued, f Frame) []byte {
	pcm := f.PCM
	if f.Opus != nil {
		if p.volume == 1 {
			return f.Opus
		}
		if q.dec == nil {
			q.dec, _ = opus.NewDecoder(48000, channels)
		}
		n, err := q.dec.DecodeFloat32(f.Opus, p.pcm)
		if err != nil {
			return nil
		}
		pcm = p.pcm[:n*channels]
	}
	if len(pcm) != frameSamples*channels {
		padded := make([]float32, frameSamples*channels)
		copy(padded, pcm)
		pcm = padded
	}
	if p.volume != 1 {
		scaled := make([]float32, len(pcm))
		for i, s := range pcm {
			v := s * float32(p.volume)
			scaled[i] = min(max(v, -1), 1)
		}
		pcm = scaled
	}
	if p.enc == nil {
		var err error
		if p.enc, err = opus.NewEncoder(48000, channels, opus.AppAudio); err != nil {
			return nil
		}
		_ = p.enc.SetBitrate(maxBitrate)
		_ = p.enc.SetComplexity(10)
	}
	n, err := p.enc.EncodeFloat32(pcm, p.encBuf)
	if err != nil {
		return nil
	}
	out := make([]byte, n)
	copy(out, p.encBuf[:n])
	return out
}

// preloadLocked starts the next song 20 s before this one ends (no gap between songs).
func (p *Player) preloadLocked() {
	if len(p.queue) < 2 || p.queue[1].stream != nil {
		return
	}
	cur := p.queue[0]
	if cur.info.Duration == nil || *cur.info.Duration <= 25 {
		return
	}
	if cur.frames*20/1000 >= int64(*cur.info.Duration)-20 {
		p.start(p.queue[1])
	}
}

// finishLocked: the current song ended (or failed).
func (p *Player) finishLocked() {
	cur := p.queue[0]
	if cur.frames == 0 {
		info := cur.info
		go p.announce(p.bot.Embed(fmt.Sprintf("⚠️ Couldn't play %s, skipping it.", info.Label())))
		if cur.stream != nil && cur.stream.Err != nil {
			log.Printf("track failed (%s): %v", info.URL, cur.stream.Err)
		}
	}
	if cur.stream != nil {
		cur.stream.Stop()
	}
	p.queue = p.queue[1:]
	if len(p.queue) == 0 {
		p.paused = false // or the next /play would start paused
		p.bot.scheduleIdleCheck(p.guild)
	}
}

func (p *Player) announce(e discord.Embed) {
	p.mu.Lock()
	text := p.text
	p.mu.Unlock()
	if text != 0 {
		p.bot.SendEmbed(text, e)
	}
}

func (p *Player) announceNowPlaying(t *TrackInfo) {
	var extra string
	if t.Artist != nil {
		extra += "by " + *t.Artist + " • "
	}
	if t.Duration != nil {
		extra += FmtDuration(*t.Duration) + " • "
	}
	e := p.bot.Embed(fmt.Sprintf("🎶 **Now playing** %s\n%srequested by **%s**", t.Label(), extra, t.RequestedBy))
	if t.Thumbnail != nil {
		e = e.WithThumbnail(*t.Thumbnail)
	}
	p.announce(e)
}

/* ---------------- voice connection ---------------- */

func (b *Bot) UserVoiceChannel(guild, user snowflake.ID) snowflake.ID {
	if vs, ok := b.Client.Caches.VoiceState(guild, user); ok && vs.ChannelID != nil {
		return *vs.ChannelID
	}
	return 0
}

// BotChannel is the voice channel the bot is in (0 = none).
func (b *Bot) BotChannel(guild snowflake.ID) snowflake.ID {
	p := b.player(guild, false)
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn == nil {
		return 0
	}
	return p.channel
}

// listeners counts humans (not bots) in a voice channel.
func (b *Bot) listeners(guild, channel snowflake.ID) int {
	n := 0
	for vs := range b.Client.Caches.VoiceStates(guild) {
		if vs.ChannelID == nil || *vs.ChannelID != channel {
			continue
		}
		if m, ok := b.Client.Caches.Member(guild, vs.UserID); ok && m.User.Bot {
			continue
		}
		n++
	}
	return n
}

// moved: someone dragged the bot to another voice channel.
func (b *Bot) moved(guild, channel snowflake.ID) {
	if p := b.player(guild, false); p != nil {
		p.mu.Lock()
		if p.conn != nil {
			p.channel = channel
		}
		p.mu.Unlock()
	}
}

func (b *Bot) connect(p *Player, channel snowflake.ID) error {
	p.connectMu.Lock()
	defer p.connectMu.Unlock()
	p.mu.Lock()
	same := p.conn != nil && p.channel == channel
	p.mu.Unlock()
	if same {
		return nil
	}
	conn := b.Client.VoiceManager.GetConn(p.guild)
	if conn == nil {
		conn = b.Client.VoiceManager.CreateConn(p.guild)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := conn.Open(ctx, channel, false, true); err != nil { // deafened: we never listen
		// leave properly, and forget the old connection: it's gone too
		p.mu.Lock()
		p.conn, p.channel = nil, 0
		p.mu.Unlock()
		closeCtx, cancelClose := context.WithTimeout(context.Background(), 5*time.Second)
		conn.Close(closeCtx)
		cancelClose()
		return fmt.Errorf("I couldn't join <#%d> (%v). Check that I can **Connect** and **Speak** there", channel, err)
	}
	conn.SetOpusFrameProvider(p)
	p.mu.Lock()
	p.conn, p.channel = conn, channel
	p.mu.Unlock()
	return nil
}

// Play plays (or queues) `query`, joining `voiceCh` or the user's voice channel.
func (b *Bot) Play(guild, user snowflake.ID, userName string, text, voiceCh snowflake.ID, query string) (string, error) {
	current := b.BotChannel(guild)
	target := voiceCh
	if target == 0 {
		target = b.UserVoiceChannel(guild, user)
	}
	if target == 0 {
		target = current
	}
	if target == 0 {
		return "", errors.New("join a voice channel first, then try again")
	}
	p := b.player(guild, true)
	p.mu.Lock()
	busy := len(p.queue) > 0
	p.mu.Unlock()
	if current != 0 && current != target && busy {
		return "", fmt.Errorf("I'm already playing music in <#%d>. Join that channel, or `stop` the music first", current)
	}
	if perms, ok := b.BotPermsIn(guild, target); ok && (!perms.Has(discord.PermissionConnect) || !perms.Has(discord.PermissionSpeak)) {
		return "", fmt.Errorf("I need the **Connect** and **Speak** permissions in <#%d>", target)
	}

	// If nothing is playing, start downloading right away, while we look the
	// song up (saves the lookup time before the music starts).
	q := strings.Trim(strings.TrimSpace(query), "<>")
	var prewarm *Stream
	if _, _, isSpotify := spotifyRef(q); !busy && !isSpotify && q != "" {
		source := q
		if !isLink(q) {
			source = "ytsearch1:" + q
		} else if err := checkLink(q); err != nil {
			return "", err
		}
		prewarm = StartStream(source)
	}

	tracks, err := b.Resolve(query, userName)
	if err != nil || len(tracks) != 1 {
		if prewarm != nil {
			prewarm.Stop() // a playlist (or nothing): the pre-started download isn't the right song
			prewarm = nil
		}
	}
	if err != nil {
		return "", err
	}
	if err := b.connect(p, target); err != nil {
		if prewarm != nil {
			prewarm.Stop()
		}
		return "", err
	}

	p.mu.Lock()
	if text != 0 {
		p.text = text
	}
	wasEmpty := len(p.queue) == 0
	room := MaxQueue - len(p.queue)
	if room <= 0 {
		p.mu.Unlock()
		if prewarm != nil {
			prewarm.Stop()
		}
		return "", fmt.Errorf("the queue is full (%d songs)", MaxQueue)
	}
	added := min(room, len(tracks))
	for i, t := range tracks[:added] {
		qd := &queued{info: t}
		if i == 0 && prewarm != nil && wasEmpty {
			qd.stream = prewarm
			prewarm = nil
		}
		p.queue = append(p.queue, qd)
	}
	pos := len(p.queue) - 1
	p.mu.Unlock()
	if prewarm != nil {
		prewarm.Stop()
	}

	first := tracks[0]
	var msg string
	if added == 1 {
		length := ""
		if first.Duration != nil {
			length = fmt.Sprintf(" `%s`", FmtDuration(*first.Duration))
		}
		if wasEmpty {
			msg = fmt.Sprintf("▶️ Playing %s%s", first.Label(), length)
		} else {
			msg = fmt.Sprintf("➕ Queued %s%s (#%d in line)", first.Label(), length, pos)
		}
	} else {
		msg = fmt.Sprintf("➕ Added **%d** songs to the queue.", added)
	}
	if added < len(tracks) {
		msg += fmt.Sprintf(" (%d didn't fit — the queue holds %d.)", len(tracks)-added, MaxQueue)
	}
	if current != target {
		msg += fmt.Sprintf("\nJoined <#%d>.", target)
	}
	return msg, nil
}

/* ---------------- controls ---------------- */

var errNothingPlaying = errors.New("nothing is playing")

func (b *Bot) withQueue(guild snowflake.ID, f func(p *Player) (string, error)) (string, error) {
	p := b.player(guild, false)
	if p == nil {
		return "", errNothingPlaying
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queue) == 0 {
		return "", errNothingPlaying
	}
	return f(p)
}

func (b *Bot) Skip(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) {
		cur := p.queue[0]
		cur.frames = max(cur.frames, 1) // don't report it as failed
		label := cur.info.Label()
		p.finishLocked()
		return "⏭️ Skipped " + label, nil
	})
}

func (b *Bot) Pause(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) { p.paused = true; return "⏸️ Paused.", nil })
}

func (b *Bot) Resume(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) { p.paused = false; return "▶️ Resumed.", nil })
}

func (p *Player) clearLocked() {
	for _, q := range p.queue {
		if q.stream != nil {
			q.stream.Stop()
		}
	}
	p.queue = nil
	p.paused = false
}

func (b *Bot) Stop(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) {
		p.clearLocked()
		b.scheduleIdleCheck(guild)
		return "⏹️ Stopped the music and cleared the queue.", nil
	})
}

func (b *Bot) Leave(guild snowflake.ID) (string, error) {
	p := b.player(guild, false)
	if p == nil || b.BotChannel(guild) == 0 {
		return "", errors.New("I'm not in a voice channel")
	}
	b.disconnect(guild)
	return "👋 Left the voice channel.", nil
}

func (b *Bot) disconnect(guild snowflake.ID) {
	p := b.player(guild, false)
	if p == nil {
		return
	}
	p.mu.Lock()
	p.clearLocked()
	conn := p.conn
	p.conn, p.channel = nil, 0
	p.mu.Unlock()
	if conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		conn.Close(ctx)
		cancel()
	}
}

func (b *Bot) Shuffle(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) {
		if len(p.queue) < 3 {
			return "", errors.New("not enough songs in the queue to shuffle")
		}
		rest := p.queue[1:]
		rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
		for _, q := range p.queue[2:] { // only the next song should be preloading
			if q.stream != nil {
				q.stream.Stop()
				q.stream = nil
			}
		}
		return "🔀 Shuffled the queue.", nil
	})
}

// Remove song #pos (1 = the next song).
func (b *Bot) Remove(guild snowflake.ID, pos int) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) {
		if pos < 1 || pos >= len(p.queue) {
			return "", fmt.Errorf("there's no song #%d in the queue", pos)
		}
		q := p.queue[pos]
		if q.stream != nil {
			q.stream.Stop()
		}
		p.queue = append(p.queue[:pos], p.queue[pos+1:]...)
		return "🗑️ Removed " + q.info.Label(), nil
	})
}

// SetVolume in percent (0-200).
func (b *Bot) SetVolume(guild snowflake.ID, pct int) (string, error) {
	pct = min(max(pct, 0), 200)
	p := b.player(guild, true)
	p.mu.Lock()
	p.volume = float64(pct) / 100
	p.mu.Unlock()
	if pct == 100 {
		return "🔊 Volume set to **100%** — the original audio is sent untouched (best quality).", nil
	}
	return fmt.Sprintf("🔊 Volume set to **%d%%**. Tip: 100%% sends the original audio untouched; for quieter music, turn the bot down in Discord (right-click it → User Volume) instead.", pct), nil
}

type NowInfo struct {
	TrackInfo
	Position uint64 `json:"position"`
	Paused   bool   `json:"paused"`
}

type Snapshot struct {
	VoiceChannel *string     `json:"voice_channel"`
	Current      *NowInfo    `json:"current"`
	Queue        []TrackInfo `json:"queue"`
	Volume       int         `json:"volume"`
}

func (b *Bot) Snapshot(guild snowflake.ID) Snapshot {
	s := Snapshot{Queue: []TrackInfo{}, Volume: b.Cfg.MusicVolume}
	p := b.player(guild, false)
	if p == nil {
		return s
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s.Volume = int(p.volume*100 + 0.5)
	if p.conn != nil {
		s.VoiceChannel = ptr(p.channel.String())
	}
	for i, q := range p.queue {
		if i == 0 {
			s.Current = &NowInfo{TrackInfo: *q.info, Position: uint64(q.frames * 20 / 1000), Paused: p.paused}
		} else {
			s.Queue = append(s.Queue, *q.info)
		}
	}
	return s
}

func (b *Bot) QueueEmbed(guild snowflake.ID) discord.Embed {
	s := b.Snapshot(guild)
	if s.Current == nil {
		return b.Embed("Nothing is playing. Use `/play` to start.")
	}
	icon := "🎶"
	if s.Current.Paused {
		icon = "⏸️"
	}
	total := "live"
	if s.Current.Duration != nil {
		total = FmtDuration(*s.Current.Duration)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s **Now:** %s `%s/%s`\n\n", icon, s.Current.Label(), FmtDuration(s.Current.Position), total)
	var sum uint64
	for i, t := range s.Queue {
		if t.Duration != nil {
			sum += *t.Duration
		}
		if i < 10 {
			d := ""
			if t.Duration != nil {
				d = "`" + FmtDuration(*t.Duration) + "`"
			}
			fmt.Fprintf(&sb, "`%d.` %s %s\n", i+1, t.Label(), d)
		}
	}
	if len(s.Queue) > 10 {
		fmt.Fprintf(&sb, "…and %d more\n", len(s.Queue)-10)
	}
	text := []rune(sb.String())
	if len(text) > 4000 {
		text = text[:4000]
	}
	return b.Embed(string(text)).WithTitle("Queue").
		WithFooterText(fmt.Sprintf("%d songs • %s • volume %d%%", len(s.Queue), FmtDuration(sum), s.Volume))
}

// scheduleIdleCheck leaves after a while if nothing is queued or nobody is
// listening. Calling it again starts the wait over.
func (b *Bot) scheduleIdleCheck(guild snowflake.ID) {
	p := b.player(guild, false)
	if p == nil {
		return
	}
	p.idleMu.Lock()
	defer p.idleMu.Unlock()
	if p.idle != nil {
		p.idle.Stop()
	}
	p.idle = time.AfterFunc(idleLeave, func() {
		ch := b.BotChannel(guild)
		if ch == 0 {
			return
		}
		p.mu.Lock()
		empty := len(p.queue) == 0
		p.mu.Unlock()
		if empty || b.listeners(guild, ch) == 0 {
			b.disconnect(guild)
			why := "nobody was listening"
			if empty {
				why = "nothing was playing"
			}
			p.announce(b.Embed("👋 Left the voice channel because " + why + "."))
		}
	})
}
