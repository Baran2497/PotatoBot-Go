package music

// Audio pipeline for one song:
//
//   the song's address (lookup.go) → ffmpeg → Go → Discord
//
// If ffmpeg can't open the address, yt-dlp downloads the song and passes it on
// to ffmpeg. That's slower to start, but it copes with more sites.
//
// * Opus sources (YouTube): ffmpeg only re-packages the Opus packets into Ogg
//   (-c:a copy, no decoding). At 100% volume those original packets go to
//   Discord untouched — no quality loss at all.
// * Other sources (SoundCloud AAC, MP3, …): ffmpeg decodes to 48 kHz 32-bit
//   float PCM and the bot encodes Opus once at the maximum bitrate (510 kbps).

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"math"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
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

// How yt-dlp downloads a song. Default YouTube clients serve the full-quality
// Opus stream; tv_embedded is used only if they send nothing at all.
var streamAttempts = [][]string{
	{"-q", "--no-warnings", "--no-playlist", "-f", ytFormat, "-o", "-"},
	{"-q", "--no-warnings", "--no-playlist", "-f", ytFormat, "--extractor-args", "youtube:player_client=tv_embedded", "-o", "-"},
}

var errStopped = errors.New("stopped")

// Frame is 20 ms of audio: either an original Opus packet or float PCM.
type Frame struct {
	Opus []byte
	PCM  []float32 // interleaved stereo, frameSamples*channels
}

// source is what a stream plays.
type source struct {
	link  string // the song's page, for yt-dlp
	audio *audio // nil: only yt-dlp can get it
}

// Stream is one playing (or preloaded) song.
type Stream struct {
	Frames  chan Frame
	IsOpus  bool
	cancel  context.CancelFunc // ends the lookup
	mu      sync.Mutex
	cmds    []*exec.Cmd
	stopped bool
	Err     error // why there's no audio; set before Frames is closed
}

// StartStream finds out what to play, in the background, then streams it. find
// is asked again if the address it gave doesn't work. If it fails, nothing is
// downloaded and Err says why. Frames is closed at the end.
func StartStream(find func(ctx context.Context, again bool) (source, error)) *Stream {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Stream{Frames: make(chan Frame, 150), cancel: cancel} // ~3 s buffer
	go func() {
		defer close(s.Frames)
		defer cancel()
		s.Err = s.run(ctx, find)
	}()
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

// Stop ends the lookup and the download (safe to call more than once).
func (s *Stream) Stop() {
	s.cancel()
	s.mu.Lock()
	s.stopped = true
	cmds := s.cmds
	s.mu.Unlock()
	for _, c := range cmds {
		_ = kill(c)
	}
	// drain so the reader goroutine can exit
	go func() {
		for range s.Frames {
		}
	}()
}

// kill also ends the program's children: on Windows yt-dlp.exe only starts
// the real yt-dlp, which would go on without it.
func kill(c *exec.Cmd) error {
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
	}
	return c.Process.Kill()
}

func (s *Stream) run(ctx context.Context, find func(ctx context.Context, again bool) (source, error)) error {
	var src source
	for _, again := range []bool{false, true} {
		var err error
		if src, err = find(ctx, again); err != nil {
			return err
		}
		if src.audio == nil {
			break
		}
		s.IsOpus = src.audio.opus
		if played, err := s.ffmpeg(src.audio.input(), nil); played || s.isStopped() {
			return nil
		} else if err != nil {
			return err
		}
		log.Print("A song's address didn't work, trying another way")
	}
	return s.download(src.link)
}

// input is what ffmpeg needs to open the address by itself.
func (a *audio) input() []string {
	args := []string{"-protocol_whitelist", "http,https,tcp,tls,httpproxy,crypto,data", // no files on this computer
		"-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_on_network_error", "1", "-reconnect_delay_max", "5"}
	if g := guardURL(); g != "" {
		args = append(args, "-http_proxy", g)
	}
	headers := ""
	for k, v := range a.headers {
		headers += strings.NewReplacer("\r", "", "\n", "").Replace(k+": "+v) + "\r\n"
	}
	if headers != "" {
		args = append(args, "-headers", headers)
	}
	return append(args, "-i", a.url)
}

// download lets yt-dlp get the song, with the first attempt that sends any audio.
func (s *Stream) download(link string) error {
	for _, a := range streamAttempts {
		dl := exec.Command("yt-dlp", slices.Concat(a, guardArgs(), []string{"--", link})...)
		out, err := dl.StdoutPipe()
		if err != nil {
			return err
		}
		if err := s.start(dl); err != nil {
			return err
		}
		br := bufio.NewReaderSize(out, 64*1024)
		head, err := br.Peek(4)
		if err == nil {
			s.IsOpus = bytes.Equal(head, []byte{0x1A, 0x45, 0xDF, 0xA3}) // WebM, from YouTube, is Opus
			_, err = s.ffmpeg([]string{"-i", "pipe:0"}, br)
			_ = kill(dl) // if ffmpeg quit early, the download would wait for a reader forever
			_ = dl.Wait()
			return err
		}
		_ = dl.Wait()
	}
	return errors.New("nothing to play (the video may be unavailable)")
}

// ffmpeg turns the input into frames until the song ends. played: was there any audio?
func (s *Stream) ffmpeg(input []string, stdin io.Reader) (played bool, err error) {
	args := slices.Concat([]string{"-hide_banner", "-loglevel", "error"}, input, []string{"-map", "0:a:0", "-vn"})
	if s.IsOpus {
		// no decoding: just move the Opus packets into Ogg pages (20 ms each, for low latency)
		args = append(args, "-c:a", "copy", "-f", "ogg", "-page_duration", "20000", "-flush_packets", "1", "pipe:1")
	} else {
		// decode once to 48 kHz float, high-quality resampling, no dithering needed
		args = append(args, "-af", "aresample=48000:filter_size=128:phase_shift=10:cutoff=0.97",
			"-ac", "2", "-f", "f32le", "pipe:1")
	}
	ff := exec.Command("ffmpeg", args...)
	ff.Stdin = stdin
	out, err := ff.StdoutPipe()
	if err == nil {
		err = s.start(ff)
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = ff.Wait() }()
	if s.IsOpus {
		return s.readOpus(out), nil
	}
	return s.readPCM(out), nil
}

func (s *Stream) readOpus(out io.Reader) (played bool) {
	r := NewOggReader(bufio.NewReaderSize(out, 32*1024))
	for skip := 2; ; skip-- { // OpusHead, OpusTags
		pkt, err := r.Next()
		if err != nil {
			if err != io.EOF && !s.isStopped() {
				log.Printf("ogg read: %v", err)
			}
			return played
		}
		if skip > 0 {
			continue
		}
		if !s.send(Frame{Opus: pkt}) {
			return played
		}
		played = true
	}
}

func (s *Stream) readPCM(out io.Reader) (played bool) {
	buf := make([]byte, frameSamples*channels*4)
	r := bufio.NewReaderSize(out, 64*1024)
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			pcm := make([]float32, frameSamples*channels)
			for i := 0; i < n/4; i++ {
				pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[i*4:]))
			}
			if !s.send(Frame{PCM: pcm}) {
				return played
			}
			played = true
		}
		if err != nil {
			return played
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
