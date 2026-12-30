package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"potatobot/internal/api"
	"potatobot/internal/config"
)

// made of pieces, so nobody takes it for a real one
var fakeToken = base64.StdEncoding.EncodeToString([]byte("123456789012345678")) + ".Gabcde." + strings.Repeat("madeup", 6)

// When FAKE_BOT is set, this test program plays the bot.
func TestMain(m *testing.M) {
	switch os.Getenv("FAKE_BOT") {
	case "run":
		os.Stderr.WriteString("12:00:00 Logged in as Test, token " + fakeToken + "\n")
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			var q api.Envelope
			_ = json.Unmarshal(sc.Bytes(), &q)
			switch q.Op {
			case "bad":
				fmt.Printf("{\"id\":%d,\"error\":\"no way\"}\n", q.ID)
			case "die":
				os.Exit(0)
			case "presence":
				fmt.Fprintf(os.Stderr, "presence %s %v\n", q.Request.Action, q.Request.On)
				fmt.Printf("{\"id\":%d,\"data\":{\"text\":\"ok %s\",\"now\":{\"next_in\":7,\"paused\":%t},\"bot\":{\"name\":\"Potato\",\"icon\":\"https://cdn.discordapp.com/x.png\"}}}\n", q.ID, q.Request.Action, os.Getenv("FAKE_PAUSED") != "")
			case "panel": // not a real request: like someone using /panel
				fmt.Printf("{\"login\":{\"code\":%q,\"user\":%q,\"name\":\"alice\",\"guild\":\"1\"}}\n{\"id\":%d}\n", q.Request.Text, q.User, q.ID)
			case "music":
				fmt.Printf("{\"id\":%d,\"data\":{\"position\":%d,\"volume\":100}}\n", q.ID, time.Now().UnixMilli())
			default:
				fmt.Printf("{\"id\":%d,\"data\":{\"op\":%q,\"user\":%q,\"owner\":%t}}\n", q.ID, q.Op, q.User, q.Owner)
			}
		}
		os.Stderr.WriteString("bye\n")
		os.Exit(0)
	case "demo":
		demoBot()
	case "crash":
		os.Exit(1)
	case "build": // one that takes too long to wait for
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "config":
		os.Stderr.WriteString("no token\nlast words") // the last line isn't finished
		os.Exit(78)
	}
	os.Exit(m.Run())
}

func fake(mode string) *runner {
	r := newRunner()
	r.restartDelay = 10 * time.Millisecond
	r.build = func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "go", "version") }
	r.exe = "no-earlier-build"
	r.bot = func() *exec.Cmd {
		os.Setenv("FAKE_BOT", mode)
		return exec.Command(os.Args[0])
	}
	return r
}

func logText(r *runner) string {
	lines, _ := r.logSince(0)
	return strings.Join(lines, "\n")
}

func waitFor(t *testing.T, r *runner, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never happened: %s; %+v\n%s", what, r.state(), logText(r))
}

func waitState(t *testing.T, r *runner, want string) {
	t.Helper()
	waitFor(t, r, want, func() bool { return r.state().State == want })
}

func TestStartAndStop(t *testing.T) {
	defer os.Unsetenv("FAKE_BOT")
	r := fake("run")
	if err := r.start(); err != nil {
		t.Fatal(err)
	}
	waitState(t, r, "online")
	if r.start() == nil || r.install() == nil {
		t.Error("a second start or an install must be refused while the bot runs")
	}
	r.stop()
	waitState(t, r, "stopped")
	log := logText(r)
	if !strings.Contains(log, "bye") {
		t.Errorf("the bot wasn't asked to shut down properly:\n%s", log)
	}
	if strings.Contains(log, fakeToken) {
		t.Error("the token shows up in the log")
	}
}

func TestStopWhileBuilding(t *testing.T) {
	t.Setenv("FAKE_BOT", "build")
	r := fake("run")
	r.build = func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, os.Args[0]) }
	if err := r.start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the build is running
	begin := time.Now()
	r.stop()
	if d := time.Since(begin); d > 8*time.Second {
		t.Errorf("stopping took %v", d)
	}
	if s := r.state(); s.State != "stopped" || s.Note != "" {
		t.Errorf("%+v", s)
	}
}

func TestAskingTheBot(t *testing.T) {
	defer os.Unsetenv("FAKE_BOT")
	r := fake("run")
	if _, err := r.ask(t.Context(), api.Envelope{Op: "servers"}); err == nil {
		t.Error("answered while the bot is stopped")
	}
	_ = r.start()
	waitState(t, r, "online")
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op := fmt.Sprint("op", i)
			if d, err := r.ask(t.Context(), api.Envelope{Op: op}); err != nil || !strings.Contains(string(d), `"`+op+`"`) {
				t.Errorf("%s got %s %v", op, d, err)
			}
		}()
	}
	wg.Wait()
	if _, err := r.ask(t.Context(), api.Envelope{Op: "bad"}); err == nil || err.Error() != "no way" {
		t.Errorf("error lost: %v", err)
	}
	if _, err := r.ask(t.Context(), api.Envelope{Op: "die"}); err == nil { // must not wait forever
		t.Error("answered although the bot died")
	}
	waitState(t, r, "stopped")
}

func TestCrashRestartsAndConfigErrorDoesNot(t *testing.T) {
	defer os.Unsetenv("FAKE_BOT")
	r := fake("crash")
	_ = r.start()
	waitFor(t, r, "two restarts", func() bool { return strings.Count(logText(r), "restarting") >= 2 })
	r.stop()
	r = fake("config")
	failed := make(chan struct{})
	r.onFail = func() { close(failed) }
	_ = r.start()
	<-failed
	if s := r.state(); s.State != "stopped" || s.Note == "" {
		t.Errorf("%+v", s)
	}
	if log := logText(r); !strings.Contains(log, "no token\nlast words") {
		t.Errorf("log: %s", log)
	}
}

func TestLog(t *testing.T) {
	r := newRunner()
	r.log("\x1b[32mgreen\x1b[0m\r\n")
	r.log(" 10%\r 50%\r done\n")
	r.log("  \\ \n")
	if got := strings.Join(r.lines, "|"); got != "green| done" {
		t.Errorf("%q", got)
	}
	for range maxLines + 10 {
		r.log("x")
	}
	if lines, next := r.logSince(maxLines + 10); len(lines) != 2 || next != maxLines+12 {
		t.Errorf("%d lines, next %v", len(lines), next)
	}
}

func inTemp(t *testing.T) {
	example, err := os.ReadFile("../" + exampleFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err := os.WriteFile(exampleFile, example, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSettings(t *testing.T) {
	inTemp(t)
	t.Setenv("DISCORD_TOKEN", "")
	s := &site{}
	if v := s.setup(); v.Error != "" || v.TokenSet || v.OwnerID != "" || !v.Tunnel || v.Name != "PotatoBot" || len(v.Features) != len(config.Switches) || !v.Features[0].On {
		t.Errorf("example: %+v", v)
	}
	const owner = "123456789012345678"
	if err := saveSettings(api.Change{Token: new(fakeToken), OwnerID: new(owner), Punishment: new("none"), Tunnel: new(false)}); err != nil {
		t.Fatal(err)
	}
	if err := saveSettings(api.Change{Name: new(" Spud "), Color: new("#FF0000"), Features: map[string]bool{"music": false}}); err != nil {
		t.Fatal(err)
	}
	v := s.setup()
	if !v.TokenSet || v.AppID != owner || v.OwnerID != owner || v.Punishment != "none" || v.Tunnel || v.Name != "Spud" || v.Emoji != "🥔" || v.Color != "#ff0000" || v.Features[0].On || !v.Features[1].On {
		t.Errorf("saved: %+v", v)
	}
	if j, _ := json.Marshal(v); strings.Contains(string(j), fakeToken[:20]) {
		t.Errorf("the token is in it: %s", j)
	}
	raw, _ := os.ReadFile(configFile)
	if !strings.Contains(string(raw), fakeToken) || !strings.Contains(string(raw), `"music_volume": 100`) {
		t.Errorf("lost the token or another setting:\n%s", raw)
	}
	for _, c := range []api.Change{{Token: new("hello")}, {Token: new("")}, {OwnerID: new("id123")}, {Punishment: new("x")}, {MaxWarnings: new(0)}, {TimeoutMinutes: new(50000)}, {Color: new("red")},
		{Name: new(" ")}, {Name: new(strings.Repeat("x", 41))}, {Link: new("javascript:alert(1)")}, {Features: map[string]bool{"nope": true}}} {
		if saveSettings(c) == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	if now, _ := os.ReadFile(configFile); string(now) != string(raw) {
		t.Error("a refused change was saved")
	}
	_ = os.WriteFile(configFile, []byte(`{"swear_punishment":" Kick", "OWNER_ID": 123456789012345678}`), 0o600) // the bot accepts this
	t.Setenv("DISCORD_TOKEN", fakeToken)
	if v := s.setup(); v.Error != "" || v.Punishment != "kick" || !v.TokenSet || v.OwnerID != owner {
		t.Errorf("settings the bot accepts: %+v", v)
	}
	_ = os.WriteFile(configFile, []byte("{broken"), 0o600)
	if saveSettings(api.Change{Tunnel: new(true)}) == nil || s.setup().Error == "" || settings().OwnerID != "" {
		t.Error("a broken config.json must not be overwritten, and makes nobody the owner")
	}
}

// The link holds a code, and other accounts on the computer can see command lines.
func TestBrowserPageIsPrivate(t *testing.T) {
	inTemp(t)
	if err := os.Mkdir("data", 0o755); err != nil {
		t.Fatal(err)
	}
	const address = "http://127.0.0.1:5000/#login=secret"
	link, err := browserPage(address)
	if err != nil || strings.Contains(link, "secret") || !strings.HasPrefix(link, "file:///") {
		t.Fatalf("%s %v", link, err)
	}
	raw, _ := os.ReadFile(browserFile)
	info, err := os.Stat(browserFile)
	if err != nil || !strings.Contains(string(raw), address) {
		t.Fatalf("%s %v", raw, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("others can read it: %v", info.Mode())
	}
}

// In Docker, config.json is a link into data/, which outlives the container.
func TestSaveKeepsALink(t *testing.T) {
	inTemp(t)
	if err := os.Mkdir("data", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("data/config.json", configFile); err != nil {
		t.Skip("no links here: ", err)
	}
	for _, name := range []string{"One", "Two"} { // the first time there's no file yet
		if err := saveSettings(api.Change{Name: new(name)}); err != nil {
			t.Fatal(err)
		}
		if raw, _ := os.ReadFile("data/config.json"); !strings.Contains(string(raw), name) {
			t.Errorf("%s isn't in data/config.json", name)
		}
	}
	if to, err := os.Readlink(configFile); err != nil || filepath.ToSlash(to) != "data/config.json" {
		t.Errorf("the link is gone: %q %v", to, err)
	}
}

// In Docker there's a finished bot and no Go: nothing to build it with is missing.
func TestReadyToRun(t *testing.T) {
	inTemp(t)
	t.Setenv("PATH", t.TempDir())
	if first := tools()[0].Name; first != "Go" {
		t.Errorf("without a bot, the first tool to install is %s", first)
	}
	if err := os.WriteFile(botExe(), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, x := range tools() {
		if x.Name == "Go" || x.Name == "libdave" {
			t.Errorf("asks for %s", x.Name)
		}
	}
	r := newRunner()
	r.build = func(context.Context) *exec.Cmd { t.Error("builds without Go"); return exec.Command("x") }
	if err := r.buildBot(t.Context()); err != nil {
		t.Error(err)
	}
}
