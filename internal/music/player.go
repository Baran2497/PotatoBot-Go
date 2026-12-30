package music

// Music: resolving links/searches into tracks, the per-server player & queue,
// and feeding Opus frames to Discord.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	"gopkg.in/hraban/opus.v2"

	"potatobot/internal/api"
	"potatobot/internal/core"
)

// artist is "" if it isn't known.
func (t *TrackInfo) artist() string {
	if t.Artist == nil {
		return ""
	}
	return *t.Artist
}

/* ---------------- Spotify → YouTube matching ---------------- */

func hasWord(hay, word string) bool {
	if strings.Contains(word, " ") {
		return strings.Contains(hay, word)
	}
	return slices.Contains(strings.FieldsFunc(hay, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), word)
}

func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, strings.ToLower(s))
}

/* ================================================================== */
/* Player                                                              */
/* ================================================================== */

type queued struct {
	info      *TrackInfo
	match     *TrackInfo // what's really playing, once looked up
	stream    *Stream
	unprepare context.CancelFunc // stops looking it up in advance; nil if that wasn't started
	dec       *opus.Decoder
	frames    int64
	announced bool
	asked     time.Time // when someone asked for it, if it plays right away
}

func (q *queued) stop() {
	if q.stream != nil {
		q.stream.Stop()
		q.stream = nil
	}
	if q.unprepare != nil {
		q.unprepare()
		q.unprepare = nil
	}
}

// Player is one server's music player. Discord's audio sender calls
// ProvideOpusFrame every 20 ms.
type Player struct {
	bot     *Music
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

	asking int  // how many /play are being worked on
	unused bool // joined, but nothing has played yet

	connectMu sync.Mutex // one voice connection attempt at a time
	idleMu    sync.Mutex
	idle      *time.Timer
}

func (b *Music) player(guild snowflake.ID, create bool) *Player {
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

func (b *Music) allPlayers() []*Player {
	b.playersMu.Lock()
	defer b.playersMu.Unlock()
	return slices.Collect(maps.Values(b.players))
}

// start starts loading a song. The caller holds p.mu, unless the song isn't in
// the queue yet; the lookup happens in the background.
func (p *Player) start(q *queued) {
	if q.stream == nil {
		q.stream = p.bot.startStream(func(ctx context.Context, again bool) (source, error) { return p.source(ctx, q, again) })
	}
}

// prepareNextLocked looks the next song up in advance, so it can start at once.
// Call it after every change to the queue: songs further back are left alone.
func (p *Player) prepareNextLocked() {
	if len(p.queue) < 2 {
		return
	}
	for _, q := range p.queue[2:] {
		q.stop()
	}
	next := p.queue[1]
	if next.stream != nil || next.unprepare != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	next.unprepare = cancel
	go func() {
		for _, again := range []bool{false, true, true} {
			src, err := p.source(ctx, next, again)
			if err != nil || src.audio == nil || !src.audio.refused(ctx) {
				return // if it failed, starting the song says why
			}
		}
	}()
}

// source finds out what to play for a queued song and where its sound is, and
// refuses it if that's blacklisted. again: the last address didn't work.
func (p *Player) source(ctx context.Context, q *queued, again bool) (source, error) {
	p.mu.Lock()
	info, song := q.info, q.match
	p.mu.Unlock()
	if song == nil {
		song = info
		if info.search {
			if song = p.bot.bestMatch(ctx, info); song == nil {
				return source{}, errors.New("couldn't find it on YouTube")
			}
		}
	}
	if info.saved && isLink(song.source) {
		if err := checkLink(song.source); err != nil {
			return source{}, err
		}
	}
	if again {
		p.bot.songs.forget(song.source, 1)
	}
	if again || song.audio == nil || time.Now().After(song.audio.until) {
		found, err := p.bot.songs.find(ctx, song.source, 1)
		switch {
		case ctx.Err() != nil:
			return source{}, ctx.Err()
		case err == nil && len(found) > 0 && !found[0].partial:
			song = found[0]
		case info.partial && !p.bot.Blacklist(p.guild).empty():
			return source{}, fmt.Errorf("couldn't look the song up: %v", err)
		case info.partial:
			return source{link: song.source}, nil // still not known what it is
		default:
			cp := *song
			cp.audio = nil
			song = &cp
		}
	}
	return source{song.source, song.audio}, p.identify(q, song)
}

// identify remembers what a queued song really is, and refuses it if that's
// blacklisted. (A blacklist entry added later is handled by dropBlacklisted.)
func (p *Player) identify(q *queued, match *TrackInfo) error {
	if match.Artist == nil && q.info.Artist != nil {
		cp := *match
		cp.Artist = q.info.Artist
		match = &cp
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	q.match = match
	if p.blockedLocked(q) {
		return errBlacklisted
	}
	return nil
}

func (p *Player) blockedLocked(q *queued) bool {
	l := p.bot.Blacklist(p.guild)
	return l.Blocks(q.info) || l.Blocks(q.match)
}

// dropBlacklisted takes newly blacklisted songs out of the queue. The next song
// starts by itself.
func (b *Music) dropBlacklisted(guild snowflake.ID) (skipped bool, removed int) {
	p := b.player(guild, false)
	if p == nil {
		return false, 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queue) == 0 {
		return false, 0
	}
	var kept []*queued
	for i, q := range p.queue {
		if !p.blockedLocked(q) {
			kept = append(kept, q)
			if q.stream != nil && q.info.partial && q.match == nil { // already started, but we don't know its real title
				go func() {
					if _, err := p.source(context.Background(), q, false); errors.Is(err, errBlacklisted) {
						b.dropBlacklisted(guild)
					}
				}()
			}
			continue
		}
		q.stop()
		if i == 0 {
			skipped = true
		} else {
			removed++
		}
	}
	p.queue = kept
	p.prepareNextLocked()
	if len(kept) == 0 {
		p.paused = false
		b.scheduleIdleCheck(guild)
	}
	return skipped, removed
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
			go func() {
				if !cur.asked.IsZero() {
					log.Printf("play: first sound after %.2fs", time.Since(cur.asked).Seconds())
				}
				p.announceNowPlaying(cur.info)
			}()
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
	if cur.info.Duration != nil && cur.frames*20/1000 >= int64(*cur.info.Duration)-20 {
		p.start(p.queue[1])
	}
}

// finishLocked: the current song ended (or failed).
func (p *Player) finishLocked() {
	cur := p.queue[0]
	if cur.frames == 0 {
		info := cur.info
		text := fmt.Sprintf("⚠️ Couldn't play %s, skipping it.", info.Label())
		if cur.stream != nil && errors.Is(cur.stream.Err, errBlacklisted) {
			text = errBlacklisted.Error() + "\nSkipped " + info.Label()
		}
		go p.announce(p.bot.Embed(text))
		if cur.stream != nil && cur.stream.Err != nil {
			log.Printf("track failed (%s): %v", info.URL, cur.stream.Err)
		}
	}
	cur.stop()
	p.queue = p.queue[1:]
	p.prepareNextLocked()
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
		extra += core.FmtDuration(*t.Duration) + " • "
	}
	e := p.bot.Embed(fmt.Sprintf("🎶 **Now playing** %s\n%srequested by **%s**", t.Label(), extra, t.RequestedBy))
	if t.Thumbnail != nil {
		e = e.WithThumbnail(*t.Thumbnail)
	}
	p.announce(e)
}

/* ---------------- voice connection ---------------- */

func (b *Music) UserVoiceChannel(guild, user snowflake.ID) snowflake.ID {
	if vs, ok := b.Client.Caches.VoiceState(guild, user); ok && vs.ChannelID != nil {
		return *vs.ChannelID
	}
	return 0
}

// BotChannel is the voice channel the bot is in (0 = none).
func (b *Music) BotChannel(guild snowflake.ID) snowflake.ID {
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
func (b *Music) listeners(guild, channel snowflake.ID) int {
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

// handleVoiceState: someone joined, left or changed their voice channel.
func (b *Music) handleVoiceState(e *events.GuildVoiceStateUpdate) {
	guild, now := e.VoiceState.GuildID, e.VoiceState.ChannelID
	bc := b.BotChannel(guild)
	if bc == 0 {
		return
	}
	switch before := e.OldVoiceState.ChannelID; {
	case e.VoiceState.UserID == e.Client().ID() && now == nil:
		b.disconnect(guild) // kicked / disconnected: clean up the player
	case e.VoiceState.UserID == e.Client().ID(): // someone dragged the bot to another channel
		p := b.player(guild, false)
		p.mu.Lock()
		if p.conn != nil {
			p.channel = *now
		}
		p.mu.Unlock()
	case before != nil && *before == bc && (now == nil || *now != bc):
		b.scheduleIdleCheck(guild) // leaves a while after everyone else did
	}
}

func (b *Music) connect(p *Player, channel snowflake.ID) error {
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
	begin := time.Now()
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
	log.Printf("play: joined the voice channel in %.2fs", time.Since(begin).Seconds())
	conn.SetOpusFrameProvider(p)
	p.mu.Lock()
	p.conn, p.channel, p.unused = conn, channel, true
	p.mu.Unlock()
	return nil
}

// leaveUnused: a /play that failed leaves the channel it joined, unless
// something else is playing or about to.
func (b *Music) leaveUnused(p *Player) {
	p.connectMu.Lock() // a new /play joins again after this
	defer p.connectMu.Unlock()
	p.mu.Lock()
	conn := p.conn
	if conn == nil || !p.unused || p.asking > 0 || len(p.queue) > 0 {
		p.mu.Unlock()
		return
	}
	p.conn, p.channel = nil, 0
	p.mu.Unlock()
	closeConn(conn)
}

func closeConn(conn voice.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn.Close(ctx)
}

// Play plays (or queues) `query`, joining `voiceCh` or the user's voice channel.
func (b *Music) Play(guild, user snowflake.ID, userName string, text, voiceCh snowflake.ID, query string) (msg string, err error) {
	return b.enqueue(guild, user, userName, text, voiceCh, query, nil)
}

// enqueue is Play, also for songs that are known already: then query isn't used.
func (b *Music) enqueue(guild, user snowflake.ID, userName string, text, voiceCh snowflake.ID, query string, tracks []*TrackInfo) (msg string, err error) {
	asked := time.Now()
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
	p.asking++
	p.mu.Unlock()
	joined := make(chan error, 1)
	joining := false
	defer func() {
		p.mu.Lock()
		p.asking--
		p.mu.Unlock()
		if err != nil {
			go func() {
				if joining {
					<-joined
				}
				b.leaveUnused(p)
			}()
		}
	}()
	if current != 0 && current != target && busy {
		return "", fmt.Errorf("I'm already playing music in <#%d>. Join that channel, or `stop` the music first", current)
	}
	if perms, ok := b.BotPermsIn(guild, target); ok && (!perms.Has(discord.PermissionConnect) || !perms.Has(discord.PermissionSpeak)) {
		return "", fmt.Errorf("I need the **Connect** and **Speak** permissions in <#%d>", target)
	}

	q := trimLink(query)
	if tracks == nil && b.Blacklist(guild).blocksRequest(q) {
		return "", errBlacklisted
	}

	// joining takes about as long as looking the song up, so do both at once
	if current == 0 {
		joining = true
		go func() { joined <- b.connect(p, target) }()
	}
	if tracks == nil {
		if tracks, err = b.Resolve(context.Background(), q); err != nil {
			return "", err
		}
	}
	lookedUp := time.Now()
	for _, t := range tracks {
		t.RequestedBy = userName
	}
	total := len(tracks)
	if tracks = b.allowed(guild, tracks); len(tracks) == 0 {
		return "", allBlocked(total)
	}
	first := &queued{info: tracks[0], asked: asked}
	inQueue := false
	defer func() {
		if !inQueue {
			first.stop()
		}
	}()
	if !busy {
		p.start(first) // it can already load while we're joining
	}
	if joining {
		joining = false
		err = <-joined
	} else {
		err = b.connect(p, target)
	}
	if err != nil {
		return "", err
	}
	log.Printf("play: looked up in %.2fs, ready to play after %.2fs", lookedUp.Sub(asked).Seconds(), time.Since(asked).Seconds())

	p.mu.Lock()
	defer p.mu.Unlock()
	if text != 0 {
		p.text = text
	}
	wasEmpty := len(p.queue) == 0
	room := MaxQueue - len(p.queue)
	if room <= 0 {
		return "", fmt.Errorf("the queue is full (%d songs)", MaxQueue)
	}
	// checked again now that nothing can change the queue: either we see a new
	// blacklist entry here, or dropBlacklisted sees our songs
	if tracks = b.allowed(guild, tracks); len(tracks) == 0 {
		if wasEmpty {
			b.scheduleIdleCheck(guild)
		}
		return "", allBlocked(total)
	}
	blocked := total - len(tracks)
	added := min(room, len(tracks))
	pos := len(p.queue)
	for _, t := range tracks[:added] {
		if t == first.info {
			inQueue = true
			p.queue = append(p.queue, first)
		} else {
			p.queue = append(p.queue, &queued{info: t})
		}
	}
	if !wasEmpty {
		first.asked = time.Time{}
	}
	p.unused = false
	p.prepareNextLocked()

	if added == 1 {
		song, length := tracks[0], ""
		if song.Duration != nil {
			length = fmt.Sprintf(" `%s`", core.FmtDuration(*song.Duration))
		}
		if wasEmpty {
			msg = fmt.Sprintf("▶️ Playing %s%s", song.Label(), length)
		} else {
			msg = fmt.Sprintf("➕ Queued %s%s (#%d in line)", song.Label(), length, pos)
		}
	} else {
		msg = fmt.Sprintf("➕ Added **%d** songs to the queue.", added)
	}
	if added < len(tracks) {
		msg += fmt.Sprintf(" (%d didn't fit — the queue holds %d.)", len(tracks)-added, MaxQueue)
	}
	if blocked > 0 {
		msg += fmt.Sprintf("\n🚫 Skipped **%d** blacklisted song(s).", blocked)
	}
	if current != target {
		msg += fmt.Sprintf("\nJoined <#%d>.", target)
	}
	return msg, nil
}

// allowed leaves out the blacklisted songs.
func (b *Music) allowed(guild snowflake.ID, tracks []*TrackInfo) []*TrackInfo {
	l := b.Blacklist(guild)
	if l.empty() {
		return tracks
	}
	var ok []*TrackInfo
	for _, t := range tracks {
		if !l.Blocks(t) {
			ok = append(ok, t)
		}
	}
	return ok
}

func allBlocked(n int) error {
	if n <= 1 {
		return errBlacklisted
	}
	return fmt.Errorf("%w (All %d songs in that list are.)", errBlacklisted, n)
}

/* ---------------- controls ---------------- */

var errNothingPlaying = errors.New("nothing is playing")

func (b *Music) withQueue(guild snowflake.ID, f func(p *Player) (string, error)) (string, error) {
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

func (b *Music) Skip(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) {
		cur := p.queue[0]
		cur.frames = max(cur.frames, 1) // don't report it as failed
		label := cur.info.Label()
		p.finishLocked()
		return "⏭️ Skipped " + label, nil
	})
}

func (b *Music) Pause(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) { p.paused = true; return "⏸️ Paused.", nil })
}

func (b *Music) Resume(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) { p.paused = false; return "▶️ Resumed.", nil })
}

func (p *Player) clearLocked() {
	for _, q := range p.queue {
		q.stop()
	}
	p.queue = nil
	p.paused = false
}

func (b *Music) Stop(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) {
		p.clearLocked()
		b.scheduleIdleCheck(guild)
		return "⏹️ Stopped the music and cleared the queue.", nil
	})
}

func (b *Music) Leave(guild snowflake.ID) (string, error) {
	p := b.player(guild, false)
	if p == nil || b.BotChannel(guild) == 0 {
		return "", errors.New("I'm not in a voice channel")
	}
	b.disconnect(guild)
	return "👋 Left the voice channel.", nil
}

func (b *Music) disconnect(guild snowflake.ID) {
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
		closeConn(conn)
	}
}

func (b *Music) Shuffle(guild snowflake.ID) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) {
		if len(p.queue) < 3 {
			return "", errors.New("not enough songs in the queue to shuffle")
		}
		rest := p.queue[1:]
		rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
		p.prepareNextLocked()
		return "🔀 Shuffled the queue.", nil
	})
}

// Remove song #pos (1 = the next song).
func (b *Music) Remove(guild snowflake.ID, pos int) (string, error) {
	return b.withQueue(guild, func(p *Player) (string, error) {
		if pos < 1 || pos >= len(p.queue) {
			return "", fmt.Errorf("there's no song #%d in the queue", pos)
		}
		q := p.queue[pos]
		q.stop()
		p.queue = append(p.queue[:pos], p.queue[pos+1:]...)
		p.prepareNextLocked()
		return "🗑️ Removed " + q.info.Label(), nil
	})
}

// SetVolume in percent (0-200).
func (b *Music) SetVolume(guild snowflake.ID, pct int) (string, error) {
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
	Position uint64
	Paused   bool
}

type Snapshot struct {
	Current *NowInfo
	Queue   []TrackInfo
	Volume  int
}

func (b *Music) Snapshot(guild snowflake.ID) Snapshot {
	s := Snapshot{Queue: []TrackInfo{}, Volume: b.Cfg.MusicVolume}
	p := b.player(guild, false)
	if p == nil {
		return s
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s.Volume = int(p.volume*100 + 0.5)
	for i, q := range p.queue {
		if i == 0 {
			s.Current = &NowInfo{TrackInfo: *q.info, Position: uint64(q.frames * 20 / 1000), Paused: p.paused}
		} else {
			s.Queue = append(s.Queue, *q.info)
		}
	}
	return s
}

func (b *Music) QueueEmbed(guild snowflake.ID) discord.Embed {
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
		total = core.FmtDuration(*s.Current.Duration)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s **Now:** %s `%s/%s`\n\n", icon, s.Current.Label(), core.FmtDuration(s.Current.Position), total)
	var sum uint64
	for i, t := range s.Queue {
		if t.Duration != nil {
			sum += *t.Duration
		}
		if i < 10 {
			d := ""
			if t.Duration != nil {
				d = "`" + core.FmtDuration(*t.Duration) + "`"
			}
			fmt.Fprintf(&sb, "`%d.` %s %s\n", i+1, t.Label(), d)
		}
	}
	if len(s.Queue) > 10 {
		fmt.Fprintf(&sb, "…and %d more\n", len(s.Queue)-10)
	}
	return b.Embed(core.Truncate(sb.String(), 4000)).WithTitle("Queue").
		WithFooterText(fmt.Sprintf("%d songs • %s • volume %d%%", len(s.Queue), core.FmtDuration(sum), s.Volume))
}

// scheduleIdleCheck leaves after a while if nothing is queued or nobody is
// listening. Calling it again starts the wait over.
func (b *Music) scheduleIdleCheck(guild snowflake.ID) {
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

/* ---------------- dashboard ---------------- */

// View is a song as the dashboard shows it.
func (t *TrackInfo) View() api.Song {
	v := api.Song{Title: t.Title, Artist: t.artist(), URL: t.URL, Platform: platformOf(t.keys(), t.URL), RequestedBy: t.RequestedBy}
	v.Song, v.By = t.song()
	if t.Duration != nil {
		v.Duration = new(int64(*t.Duration))
	}
	if t.Thumbnail != nil {
		v.Cover = *t.Thumbnail
	}
	return v
}

// Overview is what's playing and what comes next.
func (b *Music) Overview(g snowflake.ID) api.Player {
	type item struct{ info, match *TrackInfo }
	var items []item
	out := api.Player{Queue: []api.Song{}, Volume: b.Cfg.MusicVolume}
	if p := b.player(g, false); p != nil {
		p.mu.Lock() // the audio loop waits for this too, so only copy
		for _, q := range p.queue {
			items = append(items, item{q.info, q.match})
		}
		out.Paused, out.Volume = p.paused, int(p.volume*100+0.5)
		if len(p.queue) > 0 {
			out.Position = int64(p.queue[0].frames * 20 / 1000)
		}
		channel, connected := p.channel, p.conn != nil
		p.mu.Unlock()
		if ch, ok := b.Client.Caches.Channel(channel); ok && connected {
			out.Channel = ch.Name()
		}
	}
	for i, it := range items {
		v := it.info.View()
		if m := it.match; m != nil {
			mv := m.View()
			if it.info.partial { // the match has the real title
				v.Title, v.Artist, v.Song, v.By, v.Duration = mv.Title, mv.Artist, mv.Song, mv.By, mv.Duration
			}
			if v.Cover == "" {
				v.Cover = mv.Cover
			}
			if it.info.search {
				v.MatchURL = m.URL
			}
		}
		if i == 0 {
			out.Current = &v
		} else {
			out.Queue = append(out.Queue, v)
		}
	}
	return out
}
