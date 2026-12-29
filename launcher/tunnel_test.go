package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestTunnel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell")
	}
	if _, err := exec.LookPath("cloudflared"); err != nil {
		t.Skip("cloudflared isn't installed") // want() looks for it; the test never runs it
	}
	inTemp(t)
	_ = os.Mkdir("data", 0o755)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	changed := make(chan struct{}, 10)
	tun := newTunnel(ln, func(s string) { t.Log(s) }, func() { changed <- struct{}{} })
	got := make(chan string, 1)
	tun.command = func(ctx context.Context, local string) *exec.Cmd {
		got <- local
		return exec.CommandContext(ctx, "sh", "-c", "echo 'see https://developers.cloudflare.com/x' >&2; echo '|  https://two-words.trycloudflare.com  |' >&2; exec sleep 20")
	}
	tun.retry = time.Millisecond
	works := tun.command
	tun.command = func(ctx context.Context, _ string) *exec.Cmd {
		tun.command = works // only the first start fails
		return exec.CommandContext(ctx, "./no-such-program")
	}
	tun.want(true)
	tun.want(true) // once is enough
	if local := <-got; local != "http://"+ln.Addr().String() {
		t.Errorf("points at %s", local)
	}
	<-changed
	if a := tun.address(); a != "https://two-words.trycloudflare.com" {
		t.Errorf("address %q", a)
	}
	if _, err := os.Stat(tunnelFile); err != nil {
		t.Error("not remembered for after a crash")
	}
	// closed and opened again at once: the old one mustn't take the new one's address
	tun.want(false)
	tun.want(true)
	<-got
	<-changed // the old one is gone
	<-changed // the new one is there
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(tunnelFile); err != nil || tun.address() == "" {
		t.Errorf("lost the new tunnel: %q %v", tun.address(), err)
	}
	tun.want(false)
	<-changed
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(tunnelFile); err == nil || tun.address() != "" {
		t.Error("still there after closing")
	}
}
