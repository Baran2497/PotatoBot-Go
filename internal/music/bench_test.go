package music

import (
	"fmt"
	"math"
	"testing"

	"gopkg.in/hraban/opus.v2"

	"potatobot/internal/config"
	"potatobot/internal/core"
)

func BenchmarkBlacklist(b *testing.B) {
	var entries []BlacklistEntry
	for i := range maxBlacklist {
		e := BlacklistEntry{Match: []string{matchLink, matchTitle, matchTitleBy, matchKeyword}[i%4], Title: fmt.Sprintf("Blocked Song %d", i), Artist: "Someone"}
		if e.Match == matchLink {
			e.Keys = []string{fmt.Sprintf("youtube:%011d", i)}
		}
		entries = append(entries, e)
	}
	l := newBlacklist(entries)
	song := track("Rick Astley - Never Gonna Give You Up (Official Video) (4K Remaster)", "Rick Astley", rick)
	for b.Loop() {
		if l.Blocks(song) {
			b.Fatal("blocked")
		}
	}
}

func BenchmarkProvideOpusFrame(b *testing.B) {
	enc, err := opus.NewEncoder(48000, channels, opus.AppAudio)
	if err != nil {
		b.Fatal(err)
	}
	pcm := make([]float32, frameSamples*channels)
	for i := range pcm {
		pcm[i] = float32(math.Sin(float64(i/channels) * 2 * math.Pi * 440 / 48000))
	}
	pkt := make([]byte, 4000)
	n, err := enc.EncodeFloat32(pcm, pkt)
	if err != nil {
		b.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		volume int
		frame  Frame
	}{
		{"original", 100, Frame{Opus: pkt[:n]}},
		{"volume", 50, Frame{Opus: pkt[:n]}},
		{"pcm", 100, Frame{PCM: pcm}},
	} {
		b.Run(c.name, func(b *testing.B) {
			p := New(core.New(&config.Config{MusicVolume: c.volume}, nil)).player(1, true)
			s := &Stream{Frames: make(chan Frame, 1)}
			p.queue = []*queued{{info: track("x", "", ""), stream: s, announced: true}}
			b.ReportAllocs()
			for b.Loop() {
				s.Frames <- c.frame
				if f, _ := p.ProvideOpusFrame(); f == nil {
					b.Fatal("no audio")
				}
			}
		})
	}
}
