package music

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/coretest"
)

// What /play answers, and that no download is left running that isn't in the queue.
func TestPlay(t *testing.T) {
	list := []*TrackInfo{}
	for i := range 150 {
		list = append(list, track(fmt.Sprint("Song ", i), "X", fmt.Sprintf("https://x.test/%d", i)))
	}
	long := track("Long", "X", rick)
	long.Duration = new(uint64(200))
	b, p, _ := fakeMusic(t, map[string][]*TrackInfo{
		"ytsearch1:one": {track("One", "X", rick)}, "ytsearch1:two": {long}, "ytsearch1:none": {},
		"https://1.1.1.1/list": list, "ytsearch1:bad": {track("Bad", "X", "https://x.test/bad")},
		"https://1.1.1.1/mixed": {track("Bad", "X", "https://x.test/bad"), track("Good", "X", "https://x.test/good")},
		"https://1.1.1.1/bad":   {track("Bad", "X", "https://x.test/bad"), track("Bad", "X", "https://x.test/bad2")},
	})
	lookupIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(host)}, nil
	}
	var mu sync.Mutex
	var streams []*Stream
	b.startStream = func(func(context.Context, bool) (source, error)) *Stream {
		s := &Stream{Frames: make(chan Frame), cancel: func() {}}
		mu.Lock()
		defer mu.Unlock()
		streams = append(streams, s)
		return s
	}
	play := func(query, want string) {
		t.Helper()
		msg, err := b.Play(coretest.Guild, coretest.Member, "alice", coretest.Channel, coretest.Channel, query)
		if err != nil {
			msg = "ERROR " + err.Error()
		}
		if msg != want {
			t.Errorf("%s:\n got %q\nwant %q", query, msg, want)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		queued := map[*Stream]bool{}
		for _, q := range p.queue {
			queued[q.stream] = true
		}
		mu.Lock()
		defer mu.Unlock()
		for _, s := range streams {
			if s.isStopped() == queued[s] {
				t.Errorf("%s: a download in the queue is stopped, or one that isn't is running (in the queue: %v)", query, queued[s])
			}
		}
	}
	play("", "ERROR tell me what to play: a link or a song name")
	play("none", "ERROR I couldn't find anything for that")
	play("nothing", "ERROR not found: ytsearch1:nothing")
	play("http://127.0.0.1/", "ERROR I can't play links to private addresses")
	play(" <one> ", "▶️ Playing [One](https://www.youtube.com/watch?v=dQw4w9WgXcQ)")
	if p.text != coretest.Channel || p.queue[0].stream == nil || p.queue[0].info.RequestedBy != "alice" {
		t.Errorf("queue: %+v", p.queue[0])
	}
	play("two", "➕ Queued [Long](https://www.youtube.com/watch?v=dQw4w9WgXcQ) `3:20` (#1 in line)")
	if _, err := b.Play(coretest.Guild, coretest.Member, "alice", 0, 999, "one"); err == nil || err.Error() != fmt.Sprintf("I'm already playing music in <#%d>. Join that channel, or `stop` the music first", coretest.Channel) {
		t.Errorf("another channel: %v", err)
	}
	play("https://1.1.1.1/list", "➕ Added **150** songs to the queue.")
	play("https://1.1.1.1/list", "➕ Added **48** songs to the queue. (102 didn't fit — the queue holds 200.)")
	play("one", "ERROR the queue is full (200 songs)")
	if _, err := b.Stop(coretest.Guild); err != nil {
		t.Fatal(err)
	}
	play("https://1.1.1.1/list", "➕ Added **150** songs to the queue.") // nothing playing, but not one song
	if _, err := b.Stop(coretest.Guild); err != nil {
		t.Fatal(err)
	}
	if _, err := b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchTitle, Title: "Bad"}); err != nil {
		t.Fatal(err)
	}
	play("bad", "ERROR "+errBlacklisted.Error())
	play("https://1.1.1.1/bad", "ERROR "+errBlacklisted.Error()+" (All 2 songs in that list are.)")
	play("https://1.1.1.1/mixed", "▶️ Playing [Good](https://x.test/good)\n🚫 Skipped **1** blacklisted song(s).")
	p.idle.Stop()

	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild})
	play("one", fmt.Sprintf("ERROR I need the **Connect** and **Speak** permissions in <#%d>", coretest.Channel))
}

func TestQueueControls(t *testing.T) {
	b, p, _ := fakeMusic(t, nil)
	var streams []*Stream
	for i := range 5 {
		s := &Stream{Frames: make(chan Frame), cancel: func() {}}
		streams = append(streams, s)
		p.queue = append(p.queue, &queued{info: track(fmt.Sprint(i), "", "https://x.test/"), stream: s})
	}
	stopped := func() string {
		out := ""
		for _, s := range streams {
			out += map[bool]string{true: "x", false: "."}[s.isStopped()]
		}
		return out
	}
	step := func(want, queue string, f func(snowflake.ID) (string, error)) {
		t.Helper()
		if _, err := f(coretest.Guild); err != nil {
			t.Error(err)
		}
		if stopped() != want || queue != "" && titles(p) != queue {
			t.Errorf("stopped %s, want %s; queue %q, want %q", stopped(), want, titles(p), queue)
		}
	}
	step("..xxx", "", func(g snowflake.ID) (string, error) { return b.Remove(g, 2) })
	step("x.xxx", "", b.Skip) // songs behind the next one aren't loading
	if p.queue[0].stream != streams[1] {
		t.Error("the wrong song plays")
	}
	if _, err := b.Shuffle(coretest.Guild); err != nil || stopped() != "x.xxx" || streams[1].isStopped() {
		t.Errorf("only the current and next song may be loading after a shuffle: %s %v", stopped(), err)
	}
	for i, q := range p.queue {
		if loading := q.stream != nil || q.unprepare != nil; loading != (i < 2) {
			t.Errorf("song %d: loading is %v", i, loading)
		}
	}
	step("xxxxx", "", b.Stop)
	if len(p.queue) != 0 || p.paused {
		t.Error("not empty")
	}
	p.idle.Stop()
}

// The next song is looked up in advance, also after the queue changed.
func TestPrepareNext(t *testing.T) {
	list := []*TrackInfo{}
	lists := map[string][]*TrackInfo{"https://1.1.1.1/list": nil}
	for i := range 6 {
		s := track(fmt.Sprint(i), "X", fmt.Sprintf("https://x.test/%d", i))
		list = append(list, s)
		full := *s
		full.audio = &audio{url: s.URL + "/sound", until: time.Now().Add(time.Hour)}
		lists[s.URL] = []*TrackInfo{&full}
	}
	lists["https://1.1.1.1/list"] = list
	b, p, _ := fakeMusic(t, lists)
	b.startStream = StartStream // it finds the address, but there's nothing to hear
	prepared := func(what string) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
			p.mu.Lock()
			next := p.queue[1]
			ok := next.match != nil && next.match.audio != nil
			for _, q := range p.queue[2:] {
				ok = ok && q.unprepare == nil && q.stream == nil
			}
			p.mu.Unlock()
			if ok {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s: song %s isn't prepared", what, next.info.Title)
			}
		}
	}
	for _, l := range lists { // nothing may really be downloaded
		for _, s := range l {
			if s.audio != nil {
				s.audio.url = "https://127.0.0.1/"
			}
		}
	}
	p.paused = true
	if _, err := b.Play(coretest.Guild, coretest.Member, "alice", 0, coretest.Channel, "https://1.1.1.1/list"); err != nil {
		t.Fatal(err)
	}
	prepared("after /play")
	for what, f := range map[string]func() (string, error){
		"remove":  func() (string, error) { return b.Remove(coretest.Guild, 1) },
		"shuffle": func() (string, error) { return b.Shuffle(coretest.Guild) },
		"skip":    func() (string, error) { return b.Skip(coretest.Guild) },
		"block": func() (string, error) {
			p.mu.Lock()
			next := p.queue[1].info.Title
			p.mu.Unlock()
			return b.BlacklistSong(coretest.Guild, BlacklistRequest{Match: matchTitle, Title: next})
		},
	} {
		if _, err := f(); err != nil {
			t.Fatal(what, err)
		}
		prepared("after " + what)
	}
}

type fakeVoice struct {
	voice.Conn
	open   error
	mu     sync.Mutex
	closed int
}

// YouTube sometimes refuses an address it just gave out. That's noticed while
// there's still time to ask for another one.
func TestPrepareRefused(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2" {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer site.Close()
	old := checkAddress
	defer func() { checkAddress = old }()
	checkAddress = func(string, string, syscall.RawConn) error { return nil }

	b, p, _ := fakeMusic(t, nil)
	defer b.songs.close() // before checkAddress changes back
	var asked atomic.Int32
	b.songs.ytdlp = func(_ context.Context, target string, _ int) ([]*TrackInfo, error) {
		s := track("Song", "X", target)
		s.audio = &audio{url: fmt.Sprintf("%s/%d", site.URL, asked.Add(1)), until: time.Now().Add(time.Hour)}
		return []*TrackInfo{s}, nil
	}
	p.mu.Lock()
	p.queue = []*queued{{info: track("Now", "X", "https://x.test/now")}, {info: track("Song", "X", "https://x.test/next")}}
	p.prepareNextLocked()
	next := p.queue[1]
	p.mu.Unlock()
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		p.mu.Lock()
		ok := next.match != nil && next.match.audio.url == site.URL+"/2"
		p.mu.Unlock()
		if ok {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no working address after %d lookups", asked.Load())
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := asked.Load(); n != 2 {
		t.Errorf("%d lookups, want 2", n)
	}
}

type fakeVoices struct {
	voice.Manager
	conn *fakeVoice
}

func (v fakeVoices) GetConn(snowflake.ID) voice.Conn    { return nil }
func (v fakeVoices) CreateConn(snowflake.ID) voice.Conn { return v.conn }

func (v *fakeVoice) Open(context.Context, snowflake.ID, bool, bool) error {
	time.Sleep(30 * time.Millisecond)
	return v.open
}
func (v *fakeVoice) SetOpusFrameProvider(voice.OpusFrameProvider) {}
func (v *fakeVoice) Close(context.Context) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed++
}
func (v *fakeVoice) closes() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}

// The bot joins while it looks the song up, so it has to leave again if there's no song.
func TestJoinWhileLookingUp(t *testing.T) {
	b, p, _ := fakeMusic(t, map[string][]*TrackInfo{"ytsearch1:one": {track("One", "X", rick)}})
	v := &fakeVoice{}
	b.Client.VoiceManager = fakeVoices{conn: v}
	p.conn, p.channel = nil, 0
	play := func(q string) error {
		_, err := b.Play(coretest.Guild, coretest.Member, "alice", 0, coretest.Channel, q)
		return err
	}
	left := func(want int) {
		t.Helper()
		for end := time.Now().Add(time.Second); v.closes() < want && time.Now().Before(end); time.Sleep(time.Millisecond) {
		}
		time.Sleep(10 * time.Millisecond)
		if n := v.closes(); n != want {
			t.Errorf("left %d times, want %d", n, want)
		}
	}
	if play("none") == nil {
		t.Fatal("found nothing, but no error")
	}
	left(1)
	if b.BotChannel(coretest.Guild) != 0 {
		t.Error("still in the channel")
	}

	// two at once: the one that fails may not take the other one's music away
	var wg sync.WaitGroup
	wg.Go(func() { _ = play("none") })
	wg.Go(func() {
		if err := play("one"); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	left(1)
	if b.BotChannel(coretest.Guild) != coretest.Channel || titles(p) != "One" {
		t.Errorf("channel %d, queue %q", b.BotChannel(coretest.Guild), titles(p))
	}
	if _, err := b.Stop(coretest.Guild); err != nil {
		t.Fatal(err)
	}
	_ = play("none") // it was already there: the usual wait applies
	left(1)
	b.disconnect(coretest.Guild)
	left(2)

	v.open = errors.New("no")
	if err := play("one"); err == nil || !strings.Contains(err.Error(), "I couldn't join") {
		t.Errorf("%v", err)
	}
	left(3)
	if titles(p) != "" || p.asking != 0 {
		t.Errorf("queue %q, %d asking", titles(p), p.asking)
	}
}
