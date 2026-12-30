package live

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/gateway"

	"potatobot/internal/api"
	"potatobot/internal/coretest"
	"potatobot/internal/presence"
)

// presenceTest runs the presence on a simulated clock and records what's sent.
type presenceTest struct {
	t      *testing.T
	p      *Presence
	cfg    presence.Config
	mu     sync.Mutex
	sent   []string
	at     []time.Time
	fail   error
	values map[string]string
}

func show(opts ...gateway.PresenceOpt) string {
	var m gateway.MessageDataPresenceUpdate
	for _, o := range opts {
		o(&m)
	}
	s := string(m.Status)
	for _, a := range m.Activities {
		text := a.Name
		if a.State != nil {
			text = *a.State
		}
		s += " " + []string{"playing", "streaming", "listening", "watching", "custom", "competing"}[a.Type] + ":" + text
		if a.URL != nil {
			s += "@" + *a.URL
		}
	}
	return s
}

func runPresence(t *testing.T, setup []api.Request, test func(x *presenceTest)) {
	synctest.Test(t, func(t *testing.T) {
		x := &presenceTest{t: t, cfg: presence.Default(), values: map[string]string{"servers": "2", "ping": "40"}}
		file := filepath.Join(t.TempDir(), "presence.json")
		for _, r := range setup {
			if _, err := x.cfg.Change(r); err != nil {
				t.Fatal(err)
			}
		}
		if err := presence.Save(file, x.cfg); err != nil {
			t.Fatal(err)
		}
		x.p = newPresence(file, func(_ context.Context, opts ...gateway.PresenceOpt) error {
			x.mu.Lock()
			defer x.mu.Unlock()
			if x.fail != nil {
				return x.fail
			}
			x.sent, x.at = append(x.sent, show(opts...)), append(x.at, time.Now())
			return nil
		}, func() map[string]string {
			x.mu.Lock()
			defer x.mu.Unlock()
			v := map[string]string{}
			for k, s := range x.values {
				v[k] = s
			}
			return v
		})
		ctx, stop := context.WithCancel(t.Context())
		go x.p.Run(ctx)
		test(x)
		stop()
		synctest.Wait() // synctest fails if a goroutine or timer is left over
	})
}

func (x *presenceTest) change(show bool, r api.Request) {
	x.t.Helper()
	if _, err := x.cfg.Change(r); err != nil {
		x.t.Fatal(err)
	}
	if err := presence.Save(x.p.file, x.cfg); err != nil {
		x.t.Fatal(err)
	}
	if err := x.p.Reload(show); err != nil {
		x.t.Fatal(err)
	}
}

func (x *presenceTest) login() {
	x.p.Initial()
	x.p.Connected(true)
	x.p.GuildsLoaded()
}

// want waits d and compares everything sent since the last call.
func (x *presenceTest) want(what string, d time.Duration, want ...string) {
	x.t.Helper()
	time.Sleep(d)
	synctest.Wait()
	x.mu.Lock()
	defer x.mu.Unlock()
	if got := strings.Join(x.sent, "|"); got != strings.Join(want, "|") {
		x.t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
	x.sent = nil
}

func preset(text string) api.Request {
	return api.Request{Action: "preset", Name: text, Kind: presence.Playing, Text: text}
}

func TestPresenceTypes(t *testing.T) {
	s := func(typ string) string {
		return show(presenceOpts(shownPresence{"idle", presence.Activity{Type: typ, Text: "x", URL: "u"}})...)
	}
	for typ, want := range map[string]string{presence.None: "idle", presence.Playing: "idle playing:x", presence.Streaming: "idle streaming:x@u", presence.Listening: "idle listening:x",
		presence.Watching: "idle watching:x", presence.Competing: "idle competing:x", presence.Custom: "idle custom:x"} {
		if got := s(typ); got != want {
			t.Errorf("%s: %q", typ, got)
		}
	}
	var m gateway.MessageDataPresenceUpdate
	for _, o := range presenceOpts(shownPresence{"online", presence.Activity{Type: presence.None}}) {
		o(&m)
	}
	if b, _ := json.Marshal(m); !strings.Contains(string(b), `"activities":[]`) {
		t.Errorf("no activity must be an empty list: %s", b)
	}
}

func TestPresenceApplyAndReconnect(t *testing.T) {
	runPresence(t, []api.Request{{Action: "apply", Status: "dnd", Kind: "watching", Text: "you"}}, func(x *presenceTest) {
		x.change(false, api.Request{Action: "apply", Status: "dnd", Kind: "watching", Text: "me"})
		x.want("before login", time.Hour)
		if got := show(func(m *gateway.MessageDataPresenceUpdate) { *m = *presenceOf(x.p.Initial()) }); got != "dnd watching:me" {
			t.Errorf("logs in with %q", got)
		}
		x.p.Connected(true)
		x.want("the login already had it", time.Hour)
		x.change(true, api.Request{Action: "apply", Status: "idle", Kind: "custom", Text: "Helping people"})
		x.want("applied", 0, "idle custom:Helping people")
		x.change(true, api.Request{Action: "apply", Status: "idle", Kind: "custom", Text: "Helping people"})
		x.want("nothing new", time.Hour)
		x.p.Connected(false)
		x.want("connection back", 0, "idle custom:Helping people")
		x.p.Connected(true)
		x.want("logged in again", time.Hour, "idle custom:Helping people")
		x.mu.Lock()
		x.fail = errors.New("connection lost")
		x.mu.Unlock()
		x.change(true, api.Request{Action: "apply", Status: "dnd", Kind: "none"})
		x.want("changed while the connection is down", time.Minute)
		x.mu.Lock()
		x.fail = nil
		x.mu.Unlock()
		x.p.Connected(true)
		x.want("sent after the new login", time.Minute, "dnd")
		x.change(true, api.Request{Action: "apply", Status: "dnd", Kind: "watching", Text: "me"})
		x.want("the same as at the first login", 0, "dnd watching:me")
		x.p.Connected(true)
		x.want("a later login may show something else", 0, "dnd watching:me")
		x.change(true, api.Request{Action: "apply", Status: "idle", Kind: "none"})
		x.want("clear", 0, "idle")
		x.change(true, api.Request{Action: "clear"})
		x.want("already clear", time.Hour)
		x.change(true, api.Request{Action: "apply", Status: "idle", Kind: "playing", Text: "x"})
		x.want("playing", 0, "idle playing:x")
		x.change(true, api.Request{Action: "clear"})
		x.want("cleared", time.Hour, "idle")
	})
}

func presenceOf(o gateway.ConfigOpt) *gateway.MessageDataPresenceUpdate {
	return gateway.New("", func(gateway.Gateway, gateway.EventType, int, gateway.EventData) {}, o).Presence()
}

func TestPresenceVariables(t *testing.T) {
	runPresence(t, []api.Request{{Action: "apply", Status: "online", Kind: "playing", Text: "in {servers} servers"}}, func(x *presenceTest) {
		x.p.Initial()
		x.p.Connected(true)
		x.want("servers still loading", 10*time.Second)
		x.p.GuildsLoaded()
		x.want("loaded", 0, "online playing:in 2 servers")
		x.want("unchanged", 10*time.Minute)
		x.mu.Lock()
		x.values["servers"] = "3"
		x.mu.Unlock()
		x.want("updated by itself", refreshEvery, "online playing:in 3 servers")
	})
	runPresence(t, []api.Request{{Action: "apply", Status: "online", Kind: "playing", Text: "in {servers} servers"}}, func(x *presenceTest) {
		x.p.GuildsLoaded() // events can overtake each other
		x.p.Connected(true)
		x.want("loaded before the login event", time.Second, "online playing:in 2 servers")
	})
	runPresence(t, []api.Request{{Action: "apply", Status: "online", Kind: "playing", Text: "in {servers} servers"}}, func(x *presenceTest) {
		x.p.Connected(true)
		x.want("a server is down", guildsTimeout+time.Second, "online playing:in 2 servers")
	})
}

func TestPresenceRotation(t *testing.T) {
	setup := []api.Request{preset("a"), preset("b"), preset("c"), {Action: "rotate", On: true}}
	runPresence(t, setup, func(x *presenceTest) {
		x.login()
		x.want("starts with the first, at login", 59*time.Second)
		x.want("in order", 121*time.Second, "online playing:b", "online playing:c", "online playing:a")
		time.Sleep(20 * time.Second)
		if s := x.p.State(); s.NextIn != 40 || s.Name != "a" || !s.Rotates {
			t.Errorf("state: %+v", s)
		}
		// reloading must not add timers or start the wait over
		for range 50 {
			if err := x.p.Reload(false); err != nil {
				t.Fatal(err)
			}
		}
		x.want("before the change", 39*time.Second)
		x.want("one change", time.Second, "online playing:b")

		time.Sleep(30 * time.Second)
		_, _ = x.p.Pause(true)
		x.want("paused", time.Hour)
		if s := x.p.State(); !s.Paused || s.NextIn != 30 {
			t.Errorf("paused: %+v", s)
		}
		_, _ = x.p.Pause(false)
		x.want("keeps the time left", 29*time.Second)
		x.want("continues", time.Second, "online playing:c")

		_, _ = x.p.Next()
		x.want("by hand", 59*time.Second, "online playing:a")
		x.want("the wait starts over", time.Second, "online playing:b")

		x.change(false, api.Request{Action: "enable", Entry: x.cfg.Presets[2].ID})
		x.want("c is left out", time.Minute, "online playing:a")
		x.change(false, api.Request{Action: "delete", Entry: x.cfg.Presets[0].ID})
		x.want("the shown one is deleted", 0, "online playing:b")
		x.change(false, api.Request{Action: "rotation", Interval: 10})
		x.change(true, api.Request{Action: "apply", Status: "online", Kind: "custom", Text: "main"})
		x.want("the main one, then the rotation", 10*time.Second, "online custom:main", "online playing:b")
		x.change(false, api.Request{Action: "rotate"})
		x.want("off", time.Hour, "online custom:main")
		if _, err := x.p.Pause(true); err == nil {
			t.Error("paused a rotation that's off")
		}
		if _, err := x.p.Next(); err != nil {
			t.Error(err)
		}
		x.want("one by hand stays", time.Hour, "online playing:b")
	})
}

func TestPresenceRandom(t *testing.T) {
	setup := []api.Request{preset("a"), preset("b"), preset("c"), {Action: "rotation", Random: true, Interval: 60}, {Action: "rotate", On: true}}
	runPresence(t, setup, func(x *presenceTest) {
		x.login()
		time.Sleep(200*time.Minute + time.Second)
		synctest.Wait()
		x.mu.Lock()
		defer x.mu.Unlock()
		seen := map[string]int{}
		for _, s := range x.sent {
			seen[s]++
		}
		if len(x.sent) != 200 || len(seen) != 3 { // repeating one wouldn't be sent
			t.Errorf("%d changes, %v", len(x.sent), seen)
		}
	})
}

func TestPresenceRateLimit(t *testing.T) {
	runPresence(t, []api.Request{preset("a"), preset("b")}, func(x *presenceTest) {
		x.login()
		time.Sleep(time.Minute)
		for range 41 {
			if _, err := x.p.Next(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		x.mu.Lock()
		defer x.mu.Unlock()
		for i := presenceBurst; i < len(x.at); i++ {
			if d := x.at[i].Sub(x.at[i-presenceBurst]); d <= 20*time.Second {
				t.Errorf("6 updates in %v", d)
			}
		}
		if len(x.sent) < 10 || x.sent[len(x.sent)-1] != "online playing:a" {
			t.Errorf("the last one must arrive in the end: %v", x.sent)
		}
	})
}

func TestPresenceErrors(t *testing.T) {
	runPresence(t, []api.Request{preset("a")}, func(x *presenceTest) {
		x.login()
		x.fail = errors.New("no connection")
		x.change(true, api.Request{Action: "apply", Status: "idle", Kind: "none"})
		x.want("fails", time.Minute)
		if s := x.p.State(); s.Error != "no connection" || s.Active == nil || s.Status != "online" {
			t.Errorf("%+v", s)
		}
		x.mu.Lock()
		x.fail = nil
		x.mu.Unlock()
		x.want("tries again", retryAfter, "idle")
		if s := x.p.State(); s.Error != "" || s.Status != "idle" {
			t.Errorf("%+v", s)
		}
	})
}

func TestPresenceValues(t *testing.T) {
	b, calls := coretest.Discord(t)
	p := New(b, func() (voice, playing int) { return 0, 1 })
	b.Use(b.Basics())
	p.lastPing.Store(55)
	b.Started = time.Now().Add(-26*time.Hour - 5*time.Minute)
	v := p.botValues()
	for _, want := range []string{"servers=2", "members=0", "channels=2", "voice=0", "players=1", "uptime=1d 2h", "ping=55", "commands=" + strconv.Itoa(len(b.Commands)), "version=" + version} {
		if k, val, _ := strings.Cut(want, "="); v[k] != val {
			t.Errorf("%s = %q", k, v[k])
		}
	}
	for _, x := range presence.Variables {
		if v[x.Name] == "" {
			t.Errorf("{%s} has no value", x.Name)
		}
	}
	if p.sendToDiscord(context.Background()) == nil {
		t.Error("sent without a connection")
	}
	if c := calls(); len(c) > 0 {
		t.Errorf("sent %v", c)
	}
}
