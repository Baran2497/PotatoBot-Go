package music

import (
	"context"
	"os"
	"testing"
	"time"

	"gopkg.in/hraban/opus.v2"
)

// AUDIO_TEST=1 go test -tags nolibopusfile -run TestRealAudio -v
func TestRealAudio(t *testing.T) {
	if os.Getenv("AUDIO_TEST") == "" {
		t.Skip("set AUDIO_TEST=1 (needs internet)")
	}
	for _, c := range []struct{ name, target string }{
		{"YouTube", "https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
		{"SoundCloud", "https://soundcloud.com/rudeboy2025/late-night-melancholy"},
	} {
		start := time.Now()
		songs := newFinder()
		s := StartStream(func(ctx context.Context, again bool) (source, error) {
			found, err := songs.find(ctx, c.target, 1)
			if err != nil {
				return source{}, err
			}
			return source{c.target, found[0].audio}, nil
		})
		dec, _ := opus.NewDecoder(48000, 2)
		pcm := make([]float32, 5760*2)
		sizes := map[int]int{}
		n := 0
		var first time.Duration
		for f := range s.Frames {
			if n == 0 {
				first = time.Since(start)
			}
			if f.Opus != nil {
				k, err := dec.DecodeFloat32(f.Opus, pcm)
				if err != nil {
					t.Fatalf("%s: bad opus packet: %v", c.name, err)
				}
				sizes[k]++
			} else {
				sizes[len(f.PCM)/2]++
			}
			if n++; n == 100 {
				break
			}
		}
		s.Stop()
		if n < 100 {
			t.Fatalf("%s: only %d frames (%v)", c.name, n, s.Err)
		}
		t.Logf("%s: opus passthrough=%v, samples per frame %v, first audio after %v", c.name, s.IsOpus, sizes, first)
		if c.name == "YouTube" && (!s.IsOpus || len(sizes) != 1 || sizes[960] == 0) {
			t.Fatalf("YouTube must be original 20 ms Opus packets, got %v", sizes)
		}
		if c.name == "SoundCloud" && sizes[960] < 99 {
			t.Fatalf("SoundCloud PCM frames wrong: %v", sizes)
		}
	}
}
