package main

// Audio pipeline for one song:
//
//   yt-dlp (downloads best audio) → ffmpeg → Go → Discord
//
// * Opus sources (YouTube): ffmpeg only re-packages the Opus packets into Ogg
//   (-c:a copy, no decoding). At 100% volume those original packets go to
//   Discord untouched — no quality loss at all.
// * Other sources (SoundCloud AAC, MP3, …): ffmpeg decodes to 48 kHz 32-bit
//   float PCM and the bot encodes Opus once at the maximum bitrate (510 kbps).

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"math"
	"os/exec"
	"sync"
)

const (
	frameSamples = 960 // 20 ms at 48 kHz
	channels     = 2
	maxBitrate   = 510000
)

// ytFormat: YouTube's Opus stream (skipping the dynamic-range-compressed "-drc"
// variant), else the best audio there is (e.g. SoundCloud AAC 160k).
const ytFormat = "ba[acodec=opus][format_id!*=drc]/ba[acodec=opus]/ba/b"

// Default YouTube clients serve the full-quality Opus stream; tv_embedded is
// the fallback, used only if the first one sends nothing at all.
var streamAttempts = [][]string{
	{"yt-dlp", "-q", "--no-warnings", "--no-playlist", "-f", ytFormat, "-o", "-"},
	{"yt-dlp", "-q", "--no-warnings", "--no-playlist", "-f", ytFormat, "--extractor-args", "youtube:player_client=tv_embedded", "-o", "-"},
}

var errStopped = errors.New("stopped")

// Frame is 20 ms of audio: either an original Opus packet or float PCM.
type Frame struct {
	Opus []byte
	PCM  []float32 // interleaved stereo, frameSamples*channels
}

// Stream is one playing (or preloaded) song.
type Stream struct {
	Frames  chan Frame
	IsOpus  bool
	mu      sync.Mutex
	cmds    []*exec.Cmd
	stopped bool
	Err     error
	ready   chan struct{} // closed when we know the format
}

// StartStream starts downloading `target` (a URL or "ytsearch1:…").
// Frames become available on s.Frames; it's closed at the end.
func StartStream(target string) *Stream {
	return StartStreamWith(func() string { return target })
}

// StartStreamWith works out what to play first (e.g. matching a Spotify song
// on YouTube), in the background, then streams it.
func StartStreamWith(target func() string) *Stream {
	s := &Stream{Frames: make(chan Frame, 150), ready: make(chan struct{})} // ~3 s buffer
	go s.run(target)
	return s
}

// start runs c, unless the stream was stopped. Holding the lock means Stop
// can't miss a program that's just being started.
func (s *Stream) start(c *exec.Cmd) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return errStopped
	}
	if err := c.Start(); err != nil {
		return err
	}
	s.cmds = append(s.cmds, c)
	return nil
}

// download starts the first attempt that sends any audio.
func (s *Stream) download(target string) (*exec.Cmd, *bufio.Reader, error) {
	for _, a := range streamAttempts {
		dl := exec.Command(a[0], append(append([]string{}, a[1:]...), "--", target)...)
		out, err := dl.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}
		if err := s.start(dl); err != nil {
			return nil, nil, err
		}
		br := bufio.NewReaderSize(out, 64*1024)
		if _, err := br.Peek(4); err == nil {
			return dl, br, nil
		}
		_ = dl.Wait()
	}
	return nil, nil, errors.New("nothing to play (the video may be unavailable)")
}

// Stop kills the download (safe to call more than once).
func (s *Stream) Stop() {
	s.mu.Lock()
	s.stopped = true
	cmds := s.cmds
	s.mu.Unlock()
	for _, c := range cmds {
		_ = c.Process.Kill()
	}
	// drain so the reader goroutine can exit
	go func() {
		for range s.Frames {
		}
	}()
}

func (s *Stream) fail(err error) {
	s.Err = err
	select {
	case <-s.ready:
	default:
		close(s.ready)
	}
}

func (s *Stream) run(targetFn func() string) {
	defer close(s.Frames)
	target := targetFn()
	if s.isStopped() {
		return
	}

	dl, br, err := s.download(target)
	if err != nil {
		s.fail(err)
		return
	}
	defer func() {
		_ = dl.Process.Kill() // if ffmpeg quit early, the download would wait for a reader forever
		_ = dl.Wait()
	}()

	// Sniff the container: WebM (EBML header) from YouTube is Opus.
	head, _ := br.Peek(4)
	s.IsOpus = bytes.Equal(head, []byte{0x1A, 0x45, 0xDF, 0xA3})

	args := []string{"-hide_banner", "-loglevel", "error", "-i", "pipe:0", "-map", "0:a:0", "-vn"}
	if s.IsOpus {
		// no decoding: just move the Opus packets into Ogg pages (20 ms each, for low latency)
		args = append(args, "-c:a", "copy", "-f", "ogg", "-page_duration", "20000", "-flush_packets", "1", "pipe:1")
	} else {
		// decode once to 48 kHz float, high-quality resampling, no dithering needed
		args = append(args, "-af", "aresample=48000:filter_size=128:phase_shift=10:cutoff=0.97",
			"-ac", "2", "-f", "f32le", "pipe:1")
	}
	ff := exec.Command("ffmpeg", args...)
	ff.Stdin = br
	ffOut, err := ff.StdoutPipe()
	if err == nil {
		err = s.start(ff)
	}
	if err != nil {
		s.fail(err)
		return
	}
	defer func() { _ = ff.Wait() }()
	close(s.ready)

	if s.IsOpus {
		r := NewOggReader(bufio.NewReaderSize(ffOut, 32*1024))
		skip := 2 // OpusHead, OpusTags
		for {
			pkt, err := r.Next()
			if err != nil {
				if err != io.EOF && !s.isStopped() {
					log.Printf("ogg read: %v", err)
				}
				return
			}
			if skip > 0 {
				skip--
				continue
			}
			if !s.send(Frame{Opus: pkt}) {
				return
			}
		}
	}

	buf := make([]byte, frameSamples*channels*4)
	r := bufio.NewReaderSize(ffOut, 64*1024)
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			pcm := make([]float32, frameSamples*channels)
			for i := 0; i < n/4; i++ {
				pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[i*4:]))
			}
			if !s.send(Frame{PCM: pcm}) {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Stream) isStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

func (s *Stream) send(f Frame) bool {
	if s.isStopped() {
		return false
	}
	s.Frames <- f
	return true
}

/* ---------------- Ogg ---------------- */

// OggReader returns the packets of an Ogg stream (handles packets spanning pages).
type OggReader struct {
	r       *bufio.Reader
	pending [][]byte
	partial []byte
}

func NewOggReader(r *bufio.Reader) *OggReader { return &OggReader{r: r} }

func (o *OggReader) Next() ([]byte, error) {
	for len(o.pending) == 0 {
		if err := o.readPage(); err != nil {
			return nil, err
		}
	}
	p := o.pending[0]
	o.pending = o.pending[1:]
	return p, nil
}

func (o *OggReader) readPage() error {
	var hdr [27]byte
	if _, err := io.ReadFull(o.r, hdr[:]); err != nil {
		return err
	}
	if string(hdr[:4]) != "OggS" {
		return errors.New("not an Ogg stream")
	}
	nseg := int(hdr[26])
	lacing := make([]byte, nseg)
	if _, err := io.ReadFull(o.r, lacing); err != nil {
		return err
	}
	total := 0
	for _, l := range lacing {
		total += int(l)
	}
	body := make([]byte, total)
	if _, err := io.ReadFull(o.r, body); err != nil {
		return err
	}
	pos := 0
	for _, l := range lacing {
		o.partial = append(o.partial, body[pos:pos+int(l)]...)
		pos += int(l)
		if l < 255 { // packet ends here
			o.pending = append(o.pending, o.partial)
			o.partial = nil
		}
	}
	return nil
}
