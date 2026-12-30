package main

// The dashboard's address on the internet: a free Cloudflare "quick tunnel". It
// opens when the bot has logged in for the first time, and stays open while the
// bot is off, so the owner can start it again from anywhere.

import (
	"bufio"
	"context"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// tunnelFile remembers which tunnel is ours, for after a crash.
const tunnelFile = "data/tunnel"

var tunnelRe = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

type tunnel struct {
	log     func(string)
	changed func()
	command func(ctx context.Context, local string) *exec.Cmd // replaced in tests
	retry   time.Duration                                     // the first wait; grows up to 5 minutes

	running sync.Mutex // held while a tunnel is open, so a new one waits for the old to be gone
	mu      sync.Mutex
	ln      net.Listener // only the tunnel connects here
	stop    context.CancelFunc
	url     string
}

func newTunnel(ln net.Listener, log func(string), changed func()) *tunnel {
	return &tunnel{ln: ln, log: log, changed: changed, retry: 5 * time.Second, command: func(ctx context.Context, local string) *exec.Cmd {
		return exec.CommandContext(ctx, "cloudflared", "tunnel", "--no-autoupdate", "--url", local)
	}}
}

// local is the tunnel's own port on this computer.
func (t *tunnel) local() string { return t.ln.Addr().String() }

// address is where the dashboard is on the internet, "" = nowhere.
func (t *tunnel) address() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.url
}

func (t *tunnel) set(url string) {
	t.mu.Lock()
	t.url = url
	t.mu.Unlock()
	t.changed()
}

// want opens or closes the tunnel.
func (t *tunnel) want(open bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case open && t.stop == nil:
		if _, err := exec.LookPath("cloudflared"); err != nil {
			t.log("Tip: install cloudflared (run the installer) so the dashboard works from anywhere.")
			return
		}
		var ctx context.Context
		ctx, t.stop = context.WithCancel(context.Background())
		go t.keepOpen(ctx)
	case !open && t.stop != nil:
		t.stop()
		t.stop = nil
	}
}

func (t *tunnel) keepOpen(ctx context.Context) {
	t.running.Lock()
	defer t.running.Unlock()
	if ctx.Err() != nil {
		return // closed again while waiting
	}
	local := "http://" + t.local()
	_ = os.WriteFile(tunnelFile, []byte(local), 0o600)
	for wait := t.retry; ctx.Err() == nil; wait = min(wait*2, 5*time.Minute) {
		cmd := t.command(ctx, local)
		out, err := cmd.StderrPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			for sc := bufio.NewScanner(out); sc.Scan(); {
				if u := tunnelRe.FindString(sc.Text()); u != "" && u != t.address() && !strings.HasPrefix(u, "https://api.") {
					t.set(u)
					t.log("🌍 The dashboard is online at " + u)
					wait = t.retry
				}
			}
			_ = cmd.Wait()
			t.set("")
		}
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			t.log("Could not open the dashboard to the internet, trying again later: " + err.Error())
		} else {
			t.log("The dashboard's internet address closed, opening a new one...")
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	_ = os.Remove(tunnelFile)
}

// closeOldTunnel ends the tunnel of an earlier start that crashed. Only that
// one: it's found by its port. (Windows has no pkill.)
func closeOldTunnel() {
	raw, err := os.ReadFile(tunnelFile)
	if local := string(raw); err == nil && regexp.MustCompile(`^http://127\.0\.0\.1:\d+$`).MatchString(local) {
		_ = exec.Command("pkill", "-f", "cloudflared tunnel --no-autoupdate --url "+local+"$").Run()
	}
	_ = os.Remove(tunnelFile)
}
