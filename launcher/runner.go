package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"potatobot/internal/api"
)

const maxLines = 1000

// runner runs the installer and the bot, one at a time, and keeps their output.
type runner struct {
	mu     sync.Mutex
	status string // stopped, installing, building, starting, online, restarting
	note   string // why it stopped, if something went wrong
	lines  []string
	first  int                // number of lines[0], counted from the start
	cancel context.CancelFunc // stops what's running
	done   chan struct{}      // closed when it has stopped

	news   chan struct{} // closed when any of this changes
	online bool          // has it been online since this program started?

	// questions to the running bot (see internal/dashboard)
	askMu   sync.Mutex
	in      io.WriteCloser
	lastID  int64
	waiting map[int64]chan api.Answer

	onOnline     func()          // called each time the bot has logged in
	onLogin      func(api.Login) // someone used /panel
	onFail       func()          // the bot can't run like this
	echo         bool            // also show the log in the terminal
	restartDelay time.Duration
	exe          string
	build        func(context.Context) *exec.Cmd
	bot          func() *exec.Cmd
}

func botExe() string {
	if runtime.GOOS == "windows" {
		return `.\potatobot.exe`
	}
	return "./potatobot"
}

func newRunner() *runner {
	exe := botExe()
	return &runner{status: "stopped", news: make(chan struct{}), waiting: map[int64]chan api.Answer{}, restartDelay: 5 * time.Second, exe: exe,
		build: func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, "go", "build", "-tags", "nolibopusfile", "-trimpath", "-ldflags", "-s -w", "-o", exe, ".")
		},
		bot: func() *exec.Cmd { return exec.Command(exe) },
	}
}

var (
	ansiRe   = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	secretRe = regexp.MustCompile(`[\w-]{20,}\.[\w-]{5,}\.[\w-]{20,}`)
)

func (r *runner) log(line string) {
	line = strings.TrimRight(line, "\r\n")
	if i := strings.LastIndex(line, "\r"); i >= 0 {
		line = line[i+1:] // progress bars redraw the same line
	}
	line = strings.TrimRight(ansiRe.ReplaceAllString(line, ""), " \r\n")
	line = secretRe.ReplaceAllString(line, "[token hidden]")
	if strings.Trim(line, ` -\|/`) == "" {
		return
	}
	if r.echo {
		log.Print(line)
	}
	defer r.changed()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, line)
	if extra := len(r.lines) - maxLines; extra > 0 {
		r.lines = append([]string(nil), r.lines[extra:]...)
		r.first += extra
	}
}

func (r *runner) set(status, note string) {
	r.mu.Lock()
	r.status, r.note = status, note
	r.online = r.online || status == "online"
	r.mu.Unlock()
	r.changed()
}

// changes is closed at the next change.
func (r *runner) changes() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.news
}

func (r *runner) changed() {
	r.mu.Lock()
	defer r.mu.Unlock()
	close(r.news)
	r.news = make(chan struct{})
}

func (r *runner) state() api.Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return api.Status{State: r.status, Note: r.note}
}

// logSince returns the log from line `from` on, and the next line's number.
func (r *runner) logSince(from int) ([]string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := min(max(from-r.first, 0), len(r.lines))
	return append([]string{}, r.lines[i:]...), r.first + len(r.lines)
}

func (r *runner) wasOnline() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.online
}

func (r *runner) installing() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status == "installing"
}

// begin claims the runner; only one thing runs at a time.
func (r *runner) begin(status string) (ctx context.Context, done chan struct{}, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.status {
	case "stopped":
	case "installing":
		return nil, nil, errors.New("the installation is still running")
	default:
		return nil, nil, errors.New("stop the bot first")
	}
	r.status, r.note = status, ""
	ctx, r.cancel = context.WithCancel(context.Background())
	r.done = make(chan struct{})
	return ctx, r.done, nil
}

// output runs c and logs what it prints; each line also goes to seen. If
// answers is set, it gets the standard output's lines instead of the log.
func (r *runner) output(c *exec.Cmd, seen func(string), answers func(string)) error {
	out := &lineWriter{line: func(line string) {
		r.log(line)
		if seen != nil {
			seen(line)
		}
	}}
	c.Stdout, c.Stderr = out, out
	if answers != nil {
		c.Stdout = &lineWriter{line: answers}
	}
	c.WaitDelay = 5 * time.Second
	err := c.Run()
	out.line(string(out.buf)) // the last line, if it wasn't finished
	return err
}

// lineWriter calls line for every complete line written to it.
type lineWriter struct {
	buf  []byte
	line func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.line(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
}

/* ---------------- asking the bot ---------------- */

// connect remembers the running bot's input; nil when it ended, which also
// answers everyone who's still waiting.
func (r *runner) connect(in io.WriteCloser) {
	r.askMu.Lock()
	defer r.askMu.Unlock()
	r.in = in
	for id, ch := range r.waiting {
		ch <- api.Answer{Error: "the bot stopped"}
		delete(r.waiting, id)
	}
}

func (r *runner) answered(line string) {
	var a api.Answer
	if json.Unmarshal([]byte(line), &a) != nil {
		r.log(line)
		return
	}
	if a.Login != nil {
		if r.onLogin != nil {
			r.onLogin(*a.Login)
		}
		return
	}
	r.askMu.Lock()
	defer r.askMu.Unlock()
	if ch, ok := r.waiting[a.ID]; ok {
		ch <- a
		delete(r.waiting, a.ID)
	}
}

// ask sends the bot a request and waits for the answer.
func (r *runner) ask(ctx context.Context, e api.Envelope) (json.RawMessage, error) {
	r.mu.Lock()
	online := r.status == "online"
	r.mu.Unlock()
	r.askMu.Lock()
	if !online || r.in == nil {
		r.askMu.Unlock()
		return nil, errors.New("start the bot first, and wait until it's online")
	}
	r.lastID++
	id, ch := r.lastID, make(chan api.Answer, 1)
	e.ID = id
	line, err := json.Marshal(e)
	if err == nil {
		_, err = r.in.Write(append(line, '\n'))
	}
	if err != nil {
		r.askMu.Unlock()
		return nil, errors.New("couldn't reach the bot")
	}
	r.waiting[id] = ch
	r.askMu.Unlock()
	select {
	case a := <-ch:
		if a.Error != "" {
			return nil, errors.New(a.Error)
		}
		return a.Data, nil
	case <-ctx.Done(): // whoever asked has left
	case <-time.After(5 * time.Minute): // big servers take a while
	}
	r.askMu.Lock()
	delete(r.waiting, id)
	r.askMu.Unlock()
	return nil, errors.New("the bot didn't answer in time")
}

/* ---------------- installing ---------------- */

func (r *runner) install() error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("/bin/bash", "install.command")
	case "windows":
		c = exec.Command("cmd", "/c", "install.bat")
	default:
		return errors.New("on Linux, follow the install steps in docs/install.md")
	}
	_, done, err := r.begin("installing")
	if err != nil {
		return err
	}
	c.Stdin = os.Stdin // Homebrew may ask for the computer's password in the window
	c.Env = append(os.Environ(), "POTATOBOT_GUI=1")
	go func() {
		defer close(done)
		err := r.output(c, nil, nil)
		setPath()
		if err != nil {
			r.log("Installation failed: " + err.Error())
			r.set("stopped", "The installation didn't finish. The log says why.")
			return
		}
		r.set("stopped", "")
	}()
	return nil
}

/* ---------------- the bot ---------------- */

func (r *runner) start() error {
	ctx, done, err := r.begin("building")
	if err != nil {
		return err
	}
	go func() {
		defer close(done)
		note := r.runBot(ctx)
		r.set("stopped", note)
		if note != "" && r.onFail != nil {
			r.onFail()
		}
	}()
	return nil
}

func (r *runner) buildBot(ctx context.Context) error {
	if readyToRun() {
		return nil
	}
	r.log("Building the bot (the first time takes a few minutes)...")
	b := r.build(ctx)
	b.Env = append(os.Environ(), "PKG_CONFIG_PATH="+pkgConfigPath(), "CGO_ENABLED=1")
	if runtime.GOOS == "windows" {
		b.Env = append(b.Env, "CC=gcc")
	}
	return r.output(b, nil, nil)
}

// runBot builds and runs the bot until it's stopped, restarting it when it
// crashes. Returns what to tell the user.
func (r *runner) runBot(ctx context.Context) string {
	stopped := func() bool { return ctx.Err() != nil }
	if err := r.buildBot(ctx); err != nil && !stopped() {
		r.log("Build failed: " + err.Error())
		if !exists(r.exe) {
			return "The bot couldn't be built. Check in the settings that everything is installed; the log says what went wrong."
		}
		r.log("Starting the previous build.")
	}
	for !stopped() {
		r.set("starting", "")
		c := r.bot()
		c.Env = append(os.Environ(), "POTATOBOT_GUI=1")
		// closing the bot's input tells it to shut down, on every system. That
		// also happens if this program dies, so the bot can't be left running.
		in, err := c.StdinPipe()
		if err != nil {
			return err.Error()
		}
		r.connect(in)
		ended := make(chan struct{})
		go func() {
			select {
			case <-ended:
				return
			case <-ctx.Done():
			}
			in.Close()
			select {
			case <-ended:
			case <-time.After(15 * time.Second):
				if c.Process != nil {
					_ = c.Process.Kill()
				}
			}
		}()
		err = r.output(c, func(line string) {
			if strings.Contains(line, "Logged in as") && !stopped() {
				r.set("online", "")
				if r.onOnline != nil {
					go r.onOnline()
				}
			}
		}, r.answered)
		close(ended)
		r.connect(nil)
		if stopped() {
			break
		}
		switch c.ProcessState.ExitCode() { // -1 if it never started
		case 0:
			return ""
		case 78:
			return "The bot can't start with these settings. The log says what to fix."
		}
		r.log(fmt.Sprintf("The bot stopped unexpectedly (%v), restarting...", err))
		r.set("restarting", "")
		select {
		case <-ctx.Done():
		case <-time.After(r.restartDelay):
		}
	}
	r.log("The bot stopped.")
	return ""
}

// stop stops the bot (not an installation) and waits for it.
func (r *runner) stop() {
	r.mu.Lock()
	if r.status == "stopped" || r.status == "installing" {
		r.mu.Unlock()
		return
	}
	r.cancel()
	done := r.done
	r.mu.Unlock()
	<-done
}
