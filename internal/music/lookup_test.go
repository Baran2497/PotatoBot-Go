package music

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestFinder(t *testing.T) {
	var calls, running, most atomic.Int32
	release := make(chan struct{})
	f := newFinder()
	f.ytdlp = func(ctx context.Context, target string, limit int) ([]*TrackInfo, error) {
		calls.Add(1)
		n := running.Add(1)
		defer running.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		switch target {
		case "bad":
			return nil, errors.New("no")
		case "slow":
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case "old":
			return []*TrackInfo{{Title: "old", audio: &audio{until: time.Now().Add(-time.Second)}}}, nil
		}
		return []*TrackInfo{{Title: target}}, nil
	}
	count := func(what string, want int32, do func()) {
		t.Helper()
		before := calls.Load()
		do()
		if got := calls.Load() - before; got != want {
			t.Errorf("%s: %d calls, want %d", what, got, want)
		}
	}
	find := func(target string) *TrackInfo {
		t.Helper()
		l, err := f.find(t.Context(), target, 1)
		if err != nil || len(l) != 1 {
			t.Fatalf("%s: %v %v", target, l, err)
		}
		return l[0]
	}
	count("asking twice", 1, func() {
		find("a").RequestedBy = "alice"
		if by := find("a").RequestedBy; by != "" {
			t.Errorf("the second one was requested by %q", by)
		}
	})
	count("another limit is another question", 1, func() { _, _ = f.find(t.Context(), "a", 2) })
	count("an expired address", 2, func() { find("old"); find("old") })
	count("an address that didn't work", 1, func() { f.forget("a", 1); find("a") })
	count("errors aren't remembered", 2, func() {
		for range 2 {
			if _, err := f.find(t.Context(), "bad", 1); err == nil {
				t.Error("no error")
			}
		}
	})

	// two people share a call, also if one of them gives up
	count("sharing", 1, func() {
		ctx, giveUp := context.WithCancel(t.Context())
		first := make(chan error)
		go func() { _, err := f.find(ctx, "slow", 1); first <- err }()
		for running.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		second := make(chan error)
		go func() { _, err := f.find(t.Context(), "slow", 1); second <- err }()
		for waiting := 0; waiting < 2; time.Sleep(time.Millisecond) {
			f.mu.Lock()
			waiting = f.known["1 slow"].waiting
			f.mu.Unlock()
		}
		giveUp()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		release <- struct{}{}
		if err := <-second; err != nil {
			t.Error(err)
		}
	})
	f.forget("slow", 1)
	ctx, giveUp := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer giveUp()
	if _, err := f.find(ctx, "slow", 1); err == nil {
		t.Error("no error after giving up")
	}
	f.busy.Wait() // would hang if it went on for nobody

	for i := range maxRemembered + 20 {
		find(fmt.Sprint(i))
	}
	if n := len(f.known); n != maxRemembered {
		t.Errorf("remembers %d answers", n)
	}

	most.Store(0)
	f.forget("slow", 1)
	for i := range 3 * maxLookups {
		go func() { _, _ = f.find(context.Background(), "slow", i+1) }()
	}
	for running.Load() < maxLookups {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	if n := most.Load(); n != maxLookups {
		t.Errorf("%d at the same time", n)
	}
	f.close()
	if n := running.Load(); n != 0 {
		t.Errorf("%d still running after closing", n)
	}
}

func TestReadTracks(t *testing.T) {
	now := time.Now()
	expire := now.Add(6 * time.Hour).Truncate(time.Second)
	read := func(js string) []*TrackInfo {
		t.Helper()
		var v map[string]any
		if err := json.Unmarshal([]byte(js), &v); err != nil {
			t.Fatal(err)
		}
		return readTracks(v, 2)
	}
	song := fmt.Sprintf(`{"_type":"video","title":"Song","webpage_url":"https://youtu.be/dQw4w9WgXcQ","duration":600,"acodec":"opus","ext":"webm","protocol":"https",
		"url":"https://r1.googlevideo.com/videoplayback?expire=%d","http_headers":{"User-Agent":"x"}}`, expire.Unix())
	for _, js := range []string{song, `{"_type":"playlist","entries":[` + song + `]}`} {
		l := read(js)
		if len(l) != 1 || l[0].audio == nil {
			t.Fatalf("%v", l)
		}
		if a := l[0].audio; !a.opus || a.headers["User-Agent"] != "x" || !a.until.Equal(expire.Add(-10*time.Minute-expiryHeadroom)) {
			t.Errorf("%+v", a)
		}
	}
	other := read(`{"title":"S","webpage_url":"https://soundcloud.com/a/b","acodec":"mp4a.40.2","ext":"m4a","protocol":"m3u8_native","url":"https://x.test/p.m3u8?expires=99999999999"}`)[0].audio
	if other == nil || other.opus || other.until.After(now.Add(unknownExpiry+time.Minute)) {
		t.Errorf("%+v", other)
	}
	for what, js := range map[string]string{
		"a list entry":          `{"_type":"url","title":"S","url":"https://youtu.be/dQw4w9WgXcQ"}`,
		"another protocol":      `{"title":"S","webpage_url":"https://x.test/","protocol":"rtmp","url":"rtmp://x.test/"}`,
		"a file":                `{"title":"S","webpage_url":"https://x.test/","protocol":"https","url":"file:///etc/passwd"}`,
		"a site with a session": `{"title":"S","webpage_url":"https://x.test/","protocol":"https","url":"https://x.test/a","cookies":"a=b"}`,
	} {
		if l := read(js); len(l) != 1 || l[0].audio != nil {
			t.Errorf("%s: has an address", what)
		}
	}
	if l := read(`{"_type":"playlist","entries":[null,` + song + `,` + song + `,` + song + `]}`); len(l) != 2 {
		t.Errorf("%d songs, want 2", len(l))
	}
}

// makeSong is a short song like YouTube's, and its original Opus packets.
func makeSong(t *testing.T) (file string, packets [][]byte) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
	file = filepath.Join(t.TempDir(), "song.webm")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1:sample_rate=48000",
		"-ac", "2", "-c:a", "libopus", "-frame_duration", "20", file).CombinedOutput(); err != nil {
		t.Skipf("this ffmpeg can't make Opus: %s", out)
	}
	s := &Stream{Frames: make(chan Frame, 200), cancel: func() {}, IsOpus: true}
	if ok, err := s.ffmpeg([]string{"-i", file}, nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	close(s.Frames)
	for f := range s.Frames {
		packets = append(packets, f.Opus)
	}
	return file, packets
}

// A song plays from its address; if that's refused a new one is asked for, and
// at last yt-dlp gets it.
func TestStreamAddress(t *testing.T) {
	file, want := makeSong(t)
	var mu sync.Mutex
	var asked []string
	site := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		if r.URL.Path != "/song" || r.Header.Get("X-Pass") != "yes" || r.Header.Get("X-Evil") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		http.ServeFile(w, r, file)
	})
	srv := httptest.NewServer(site)
	defer srv.Close()
	old := checkAddress
	defer func() { checkAddress = old }()
	allow := func(string, string, syscall.RawConn) error { return nil }

	play := func(first, second string) (*Stream, [][]byte) {
		s := StartStream(func(_ context.Context, again bool) (source, error) {
			path := first
			if again {
				path = second
			}
			return source{"https://x.test/page", &audio{url: srv.URL + path, headers: map[string]string{"X-Pass": "yes", "X-Other": "1\r\nX-Evil: 1"}, opus: true}}, nil
		})
		var got [][]byte
		for f := range s.Frames {
			got = append(got, f.Opus)
		}
		return s, got
	}
	same := func(got [][]byte) bool {
		return bytes.Equal(bytes.Join(got, nil), bytes.Join(want, nil)) && len(got) == len(want)
	}

	checkAddress = allow
	if s, got := play("/song", ""); !same(got) || s.Err != nil {
		t.Errorf("%d packets, want the %d original ones; %v", len(got), len(want), s.Err)
	}
	if _, got := play("/gone", "/song"); !same(got) {
		t.Errorf("a refused address: %d packets", len(got))
	}
	if runtime.GOOS == "windows" {
		return // the pretend yt-dlp is a shell script
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\ncat '"+file+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if s, got := play("/gone", "/gone"); !same(got) || !s.IsOpus {
		t.Errorf("through yt-dlp: %d packets", len(got))
	}
	// a stream address on this computer is never opened
	checkAddress = old
	srv = httptest.NewServer(site) // no connection to it is open yet
	defer srv.Close()
	mu.Lock()
	before := len(asked)
	mu.Unlock()
	if _, got := play("/song", "/song"); !same(got) || len(asked) != before {
		t.Errorf("a private address was opened: %v", asked)
	}
}
