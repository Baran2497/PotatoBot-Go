package main

// The rules of the dashboard's web server. It can be reached from the internet,
// so there's a test for each of them.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"potatobot/internal/api"
	"potatobot/internal/presence"
)

const (
	ownerID   = "200000000000000002"
	memberID  = "200000000000000003"
	tunnelURL = "https://some-words.trycloudflare.com"
)

// testSite is the real server on a made-up bot, with a port for this computer
// and one for the tunnel, like in main.
type testSite struct {
	*site
	t      *testing.T
	public string // the tunnel's port
}

func open(t *testing.T) *testSite {
	t.Helper()
	inTemp(t)
	t.Setenv("DISCORD_TOKEN", "")
	t.Cleanup(func() { os.Unsetenv("FAKE_BOT") })
	if err := saveSettings(api.Change{Token: new(fakeToken), OwnerID: new(ownerID), Tunnel: new(false)}); err != nil {
		t.Fatal(err)
	}
	listen := func() net.Listener {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return ln
	}
	here, private := listen(), listen()
	_, port, _ := net.SplitHostPort(here.Addr().String())
	run := fake("run")
	s := newSite(port, run, newTunnel(private, run.log, nil), func() {})
	s.key = "the key"
	s.tunnel.url = tunnelURL
	srv := s.server()
	go func() { _ = srv.Serve(here) }()
	go func() { _ = srv.Serve(private) }()
	t.Cleanup(func() { srv.Close(); run.stop() })
	return &testSite{s, t, private.Addr().String()}
}

// from is someone with a cookie, on one of the ports.
type from struct {
	s       *testSite
	tunnel  bool
	cookie  *http.Cookie
	headers map[string]string
}

func (f from) do(method, path, body string) *http.Response {
	f.s.t.Helper()
	at := "127.0.0.1:" + f.s.port
	if f.tunnel {
		at = f.s.public
	}
	r, err := http.NewRequest(method, "http://"+at+path, strings.NewReader(body))
	if err != nil {
		f.s.t.Fatal(err)
	}
	if f.tunnel {
		r.Host = strings.TrimPrefix(tunnelURL, "https://")
	}
	for k, v := range f.headers {
		if r.Header.Set(k, v); k == "Host" {
			r.Host = v
		}
	}
	if f.cookie != nil {
		r.AddCookie(f.cookie)
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(r)
	if err != nil {
		f.s.t.Fatal(err)
	}
	f.s.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func (f from) call(op string, body any) (int, string) {
	raw, _ := json.Marshal(body)
	resp := f.do("POST", "/api/"+op, string(raw))
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// login uses a code and keeps the cookie.
func (f from) login(code string) from {
	f.s.t.Helper()
	resp := f.do("POST", "/api/login", `{"code":"`+code+`"}`)
	if resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
		f.s.t.Fatalf("login: %d %v", resp.StatusCode, resp.Cookies())
	}
	f.cookie = resp.Cookies()[0]
	return f
}

func (s *testSite) user(id string, tunnel bool) from {
	code := "a code that is long enough " + id
	s.logins.addCode(api.Login{Code: code, User: id, Name: "name of " + id, Guild: "1"}, false)
	return from{s: s, tunnel: tunnel}.login(code)
}

func (s *testSite) here() from { return from{s: s}.login(s.logins.localCode()) }

func code(link string) string { _, c, _ := strings.Cut(link, "#login="); return c }

// Every op, asked by everyone.
func TestWhoMayDoWhat(t *testing.T) {
	s := open(t)
	_ = s.run.start()
	waitState(t, s.run, "online")
	here := s.here()
	people := []struct {
		name string
		from from
		may  api.Access
	}{
		{"nobody", from{s: s, tunnel: true}, api.Anyone},
		{"a member through the tunnel", s.user(memberID, true), api.Member},
		{"a member at the computer", s.user(memberID, false), api.Member},
		{"the owner through the tunnel", s.user(ownerID, true), api.Owner},
		{"the owner with a link from /panel, at the computer", s.user(ownerID, false), api.Owner},
		{"the computer's cookie through the tunnel", from{s: s, tunnel: true, cookie: here.cookie}, api.Anyone},
		{"the computer's cookie under the tunnel's name", from{s: s, tunnel: true, cookie: &http.Cookie{Name: "__Host-session", Value: here.cookie.Value}}, api.Anyone},
		{"the computer's cookie through a proxy", from{s: s, cookie: here.cookie, headers: map[string]string{"X-Forwarded-For": "1.2.3.4"}}, api.Anyone},
		{"at the computer", here, api.Local},
	}
	for op, info := range api.Ops {
		switch op {
		case "start", "stop", "install", "quit", "logout", "logout_all", "live", "login": // too much of an effect; the rest of this test covers the refusals
			info.Bot = false
		}
		for _, p := range people {
			if p.may >= info.Access && (op != "hello" && !info.Bot && op != "setup") {
				continue
			}
			status, body := p.from.call(op, api.Request{Guild: "1"})
			want := 200
			if p.may < info.Access {
				if want = http.StatusForbidden; p.may == api.Anyone {
					want = http.StatusUnauthorized
				}
			}
			if status != want {
				t.Errorf("%s, by %s: %d %s", op, p.name, status, body)
			}
			if strings.Contains(body, fakeToken[:20]) || strings.Contains(body, fakeToken[len(fakeToken)-20:]) {
				t.Errorf("%s shows the token to %s", op, p.name)
			}
		}
	}
	if s.run.state().State != "online" {
		t.Error("somebody stopped the bot")
	}
}

// The token and the owner can only be changed at the computer.
func TestOnlyTheComputerChangesTheToken(t *testing.T) {
	s := open(t)
	owner, here := s.user(ownerID, true), s.here()
	other := strings.Replace(fakeToken, "Gabcde", "Zzzzzz", 1)
	for _, c := range []api.Change{{Token: new(other)}, {OwnerID: new(memberID)}, {OwnerID: new(memberID), Name: new("x")}} {
		if status, body := owner.call("save", c); status != http.StatusForbidden {
			t.Errorf("%+v: %d %s", c, status, body)
		}
	}
	if c := settings(); c.Token != fakeToken || c.OwnerID != ownerID || c.Brand.Name != "PotatoBot" {
		t.Error("something changed")
	}
	if status, _ := owner.call("save", api.Change{Name: new("Spud")}); status != 200 || settings().Brand.Name != "Spud" {
		t.Error("the owner can't change the name")
	}
	if status, _ := s.user(memberID, true).call("save", api.Change{Name: new("Evil")}); status != http.StatusForbidden || settings().Brand.Name != "Spud" {
		t.Error("a member changed the settings")
	}
	// without the dashboard for members, theirs ends at once
	member := s.user(memberID, true)
	for _, on := range []bool{true, false, true} {
		if status, body := owner.call("save", api.Change{Features: map[string]bool{"dashboard": on}}); status != 200 {
			t.Fatal(body)
		}
		if status, _ := member.call("live", api.Watch{}); (status == 200) != on || !on && status != http.StatusUnauthorized {
			t.Errorf("dashboard for members %v: %d", on, status)
		}
		if status, _ := owner.call("live", api.Watch{}); status != 200 {
			t.Errorf("the owner: %d", status)
		}
	}
	if status, _ := here.call("save", api.Change{Token: new(other), OwnerID: new(memberID)}); status != 200 || settings().Token != other {
		t.Error("the computer can't change the token")
	}
	// whoever isn't the owner anymore loses it at once
	if status, _ := owner.call("setup", nil); status != http.StatusForbidden {
		t.Errorf("the old owner still sees the settings: %d", status)
	}
}

func TestCodesWorkOnceAndBriefly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLogins()
		link := func(user string) string {
			c := "a long and random code " + user + time.Now().String()
			l.addCode(api.Login{Code: c, User: user}, false)
			return c
		}
		a := link("1")
		secret, err := l.login(a, false)
		if err != nil || l.get(secret) == nil || l.get(secret).User != "1" {
			t.Fatalf("refused: %v", err)
		}
		if _, err := l.login(a, false); err == nil {
			t.Error("a code worked twice")
		}
		for _, bad := range []string{"", "x", secret} {
			if _, err := l.login(bad, true); err == nil {
				t.Errorf("accepted %q", bad)
			}
		}
		l.addCode(api.Login{Code: "short", User: "1"}, false)
		l.addCode(api.Login{Code: "long enough, but for nobody"}, false)
		if len(l.codes) != 0 {
			t.Error("bad codes were kept")
		}
		first := link("1")
		time.Sleep(time.Second)
		second := link("1")
		if _, err := l.login(first, false); err == nil {
			t.Error("an older link still works")
		}
		time.Sleep(codeTime)
		if _, err := l.login(second, false); err == nil {
			t.Error("an expired code worked")
		}
		// the start window's code is no use anywhere else, and isn't used up there
		local := l.localCode()
		if _, err := l.login(local, false); err == nil {
			t.Error("a local code worked from outside")
		}
		if s, err := l.login(local, true); err != nil || !l.get(s).local {
			t.Errorf("refused at the computer: %v", err)
		}
		time.Sleep(sessionTime)
		if l.get(secret) != nil {
			t.Error("a login lasts forever")
		}
		var secrets []string
		for range maxSessions + 3 {
			s, err := l.login(link("1"), false)
			if err != nil {
				t.Fatal(err)
			}
			secrets = append(secrets, s)
			time.Sleep(time.Second)
		}
		if len(l.sessions) != maxSessions || l.get(secrets[0]) != nil || l.get(secrets[len(secrets)-1]) == nil {
			t.Errorf("%d sessions, or the wrong ones", len(l.sessions))
		}
	})
}

// One link, opened many times at the same moment, logs in once. And one login
// can't take all connections.
func TestAtTheSameMoment(t *testing.T) {
	s := open(t)
	code := s.logins.localCode()
	var in atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if status, _ := (from{s: s}).call("login", api.Request{Code: code}); status == 200 {
				in.Add(1)
			}
		})
	}
	wg.Wait()
	if in.Load() != 1 {
		t.Errorf("one code logged in %d times", in.Load())
	}

	member := s.user(memberID, true)
	_, body := member.call("live", api.Watch{})
	var seen api.Live
	_ = json.Unmarshal([]byte(body), &seen)
	statuses := make(chan int, 10)
	for range 10 {
		wg.Go(func() { status, _ := member.call("live", api.Watch{Seen: seen.Seen}); statuses <- status })
	}
	for range 4 { // the other six wait for news
		select {
		case status := <-statuses:
			if status != http.StatusTooManyRequests {
				t.Errorf("a live call more than allowed: %d", status)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("more than six live calls for one login")
		}
	}
	s.logins.end("", true) // everyone
	s.run.changed()
	wg.Wait()
}

func TestCookiesAndLogout(t *testing.T) {
	s := open(t)
	c := s.user(memberID, true).cookie
	if c.Name != "__Host-session" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Errorf("https: %+v", c)
	}
	if c := s.here().cookie; c.Name != "session_"+s.port || !c.HttpOnly || c.Secure || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("here: %+v", c)
	}
	a, b, owner := s.user(memberID, true), s.user(memberID, true), s.user(ownerID, true)
	resp := a.do("POST", "/api/logout", "")
	if cs := resp.Cookies(); len(cs) != 1 || cs[0].MaxAge >= 0 {
		t.Errorf("the cookie stays: %v", cs)
	}
	in := func(f from) bool { status, _ := f.call("live", api.Watch{}); return status == 200 }
	if in(a) || !in(b) {
		t.Error("logging out ended the wrong session")
	}
	link := s.logins.localCode()
	if status, _ := owner.call("logout_all", nil); status != 200 || in(b) || !in(owner) {
		t.Error("the others aren't logged out")
	}
	if status, _ := (from{s: s}).call("login", api.Request{Code: link}); status == 200 {
		t.Error("an older link still works")
	}
}

func TestOtherWebsites(t *testing.T) {
	s := open(t)
	here := s.here()
	try := func(name string, want int, headers map[string]string) {
		t.Helper()
		f := here
		f.headers = headers
		if status, body := f.call("setup", nil); status != want {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	try("our page", 200, map[string]string{"Origin": "http://127.0.0.1:" + s.port, "Sec-Fetch-Site": "same-origin"})
	try("another website", 403, map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"})
	try("another program's website on this computer", 403, map[string]string{"Origin": "http://127.0.0.1:1", "Sec-Fetch-Site": "same-site"})
	try("an old browser on another website", 403, map[string]string{"Origin": "https://evil.example"})
	for _, host := range []string{"evil.example", "evil.example:" + s.port, "127.0.0.1", "127.0.0.1:1", "192.168.1.2:" + s.port, "some-words.trycloudflare.com"} {
		try("under the name "+host, 403, map[string]string{"Host": host})
	}
	if resp := (from{s: s, tunnel: true, headers: map[string]string{"Host": "127.0.0.1:" + s.port}}).do("GET", "/", ""); resp.StatusCode != 403 {
		t.Errorf("the tunnel with this computer's name: %d", resp.StatusCode)
	}
	// opened wider on purpose
	raw, _ := os.ReadFile(configFile)
	_ = os.WriteFile(configFile, []byte(strings.Replace(string(raw), `"panel_bind": "127.0.0.1"`, `"panel_bind": "0.0.0.0"`, 1)), 0o600)
	lan := from{s: s, headers: map[string]string{"Host": "192.168.1.2:" + s.port}}
	if resp := lan.do("GET", "/", ""); resp.StatusCode != 200 {
		t.Errorf("panel_bind 0.0.0.0: %d", resp.StatusCode)
	}
	if status, _ := lan.call("login", api.Request{Code: s.logins.localCode()}); status == 200 {
		t.Error("a local login under another name")
	}
	lan.headers["Host"] = "evil.example:" + s.port
	if resp := lan.do("GET", "/", ""); resp.StatusCode != 403 {
		t.Errorf("panel_bind 0.0.0.0 with a foreign name: %d", resp.StatusCode)
	}
}

func TestPageAndHeaders(t *testing.T) {
	s := open(t)
	resp := from{s: s, tunnel: true}.do("GET", "/", "")
	h := resp.Header
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self' 'wasm-unsafe-eval'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'", "style-src 'self';"} {
		if !strings.Contains(csp, want) {
			t.Errorf("policy without %s: %s", want, csp)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "'unsafe-eval'") {
		t.Errorf("policy: %s", csp)
	}
	if resp.StatusCode != 200 || h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" ||
		h.Get("Cache-Control") != "no-store" || h.Get("Strict-Transport-Security") == "" || !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Errorf("%d %v", resp.StatusCode, h)
	}
	for _, path := range []string{"/nope", "/config.json", "/../config.json", "/dist/index.html", "/api/setup"} {
		if resp := (from{s: s}).do("GET", path, ""); resp.StatusCode == 200 {
			t.Errorf("%s is there", path)
		}
	}
	if status, _ := (from{s: s}).call("nope", nil); status != 404 {
		t.Errorf("unknown op: %d", status)
	}
	here := s.here()
	if resp := here.do("POST", "/api/save", `{"name":"`+strings.Repeat("x", maxBody)+`"}`); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("too long: %d", resp.StatusCode)
	}
	if resp := here.do("POST", "/api/save", `{"name":5}`); resp.StatusCode != 400 {
		t.Errorf("nonsense: %d", resp.StatusCode)
	}
}

func TestLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := limits{used: map[string]*usage{}}
		count := func(key string) (n int) {
			for l.allow(key, 30) {
				n++
			}
			return n
		}
		if a, b := count("a"), count("b"); a != 10 || b != 10 {
			t.Errorf("at once: %d %d", a, b)
		}
		time.Sleep(10 * time.Second)
		if n := count("a"); n != 5 {
			t.Errorf("after 10 seconds: %d", n)
		}
	})
	s := open(t)
	stranger := from{s: s, tunnel: true, headers: map[string]string{"Cf-Connecting-Ip": "1.1.1.1"}}
	status := 0
	for range 20 {
		status, _ = stranger.call("login", api.Request{Code: "a guess, long enough to count"})
	}
	if status != http.StatusTooManyRequests {
		t.Errorf("20 guesses: %d", status)
	}
	stranger.headers = map[string]string{"Cf-Connecting-Ip": "2.2.2.2"}
	if status, _ := stranger.call("login", api.Request{}); status != 400 {
		t.Errorf("someone else has to wait too: %d", status)
	}
	member := s.user(memberID, true)
	for range 30 {
		status, _ = member.call("search", api.Request{Text: "x"})
	}
	if status != http.StatusTooManyRequests {
		t.Errorf("30 searches: %d", status)
	}
}

// Who has to wait after too many wrong logins can't get around it, and can't make
// it slow for everyone.
func TestLimitsCannotBeAvoided(t *testing.T) {
	s := open(t)
	guess := func(name string, f func(i int) from) {
		t.Helper()
		status := 0
		for i := range 20 {
			status, _ = f(i).call("login", api.Request{Code: "a guess, long enough to count"})
		}
		if status != http.StatusTooManyRequests {
			t.Errorf("%s: %d after 20 guesses", name, status)
		}
	}
	guess("a new made-up address each time", func(i int) from {
		return from{s: s, headers: map[string]string{"X-Forwarded-For": "1.1.1." + strconv.Itoa(i)}}
	})
	guess("all addresses of one connection", func(i int) from {
		return from{s: s, tunnel: true, headers: map[string]string{"Cf-Connecting-Ip": "2001:db8:1:2::" + strconv.Itoa(i)}}
	})
	raw, _ := os.ReadFile(configFile)
	_ = os.WriteFile(configFile, []byte(strings.Replace(string(raw), `"panel_url": ""`, `"panel_url": "https://bot.example"`, 1)), 0o600)
	guess("made up in front of your own proxy", func(i int) from {
		return from{s: s, headers: map[string]string{"Host": "bot.example", "X-Forwarded-For": "1.1.1." + strconv.Itoa(i) + ", 3.3.3.3"}}
	})
	if status, _ := (from{s: s, headers: map[string]string{"Host": "bot.example", "X-Forwarded-For": "4.4.4.4"}}).call("login", api.Request{Code: "a guess, long enough to count"}); status != 400 {
		t.Errorf("someone else behind the proxy has to wait too: %d", status)
	}

	l := limits{used: map[string]*usage{}}
	begin := time.Now()
	for i := range 40_000 {
		l.allow(strconv.Itoa(i), 30)
	}
	if took := time.Since(begin); took > time.Second {
		t.Errorf("40,000 visitors at once took %v", took)
	}
}

// Connections can't be kept busy by sending or reading slowly.
func TestSlowVisitors(t *testing.T) {
	old := bodyTime
	bodyTime = 300 * time.Millisecond
	defer func() { bodyTime = old }()
	s := open(t)
	for _, path := range []string{"/api/live", "/api/login", "/api/nope", "/nope", "/local-link", "/"} {
		conn, err := net.Dial("tcp", "127.0.0.1:"+s.port)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "POST "+path+" HTTP/1.1\r\nHost: 127.0.0.1:"+s.port+"\r\nContent-Length: 100\r\n\r\n{")
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := io.ReadAll(conn); err != nil {
			t.Errorf("%s waits for the rest: %v", path, err)
		}
	}
	// longer than any answer takes, but not forever
	if d := s.server().WriteTimeout; d < 5*time.Minute || d > 10*time.Minute {
		t.Errorf("time to take an answer: %v", d)
	}
}

// Nobody can pretend to be someone else to the bot.
func TestTheBotIsToldWhoAsks(t *testing.T) {
	s := open(t)
	_ = s.run.start()
	waitState(t, s.run, "online")
	forged := map[string]any{"guild": "1", "user": ownerID, "owner": true, "op": "ban", "id": 7}
	for _, c := range []struct {
		from from
		want string
	}{
		{s.user(memberID, true), `{"op":"play","user":"` + memberID + `","owner":false}`},
		{s.user(ownerID, true), `{"op":"play","user":"` + ownerID + `","owner":true}`},
		{s.here(), `{"op":"play","user":"` + ownerID + `","owner":true}`},
	} {
		if status, body := c.from.call("play", forged); status != 200 || strings.TrimSpace(body) != c.want {
			t.Errorf("%d %s, not %s", status, body, c.want)
		}
	}
	// a code from the bot logs in, like after /panel
	if _, err := s.run.ask(t.Context(), api.Envelope{Op: "panel", User: memberID, Request: api.Request{Text: "the code in the link from /panel"}}); err != nil {
		t.Fatal(err)
	}
	alice := from{s: s, tunnel: true}.login("the code in the link from /panel")
	if _, body := alice.call("hello", nil); !strings.Contains(body, `"me":{"name":"alice","guild":"1","owner":false,"local":false}`) {
		t.Errorf("hello: %s", body)
	}
}

func TestLive(t *testing.T) {
	s := open(t)
	live := func(f from, q api.Watch) (l api.Live) {
		t.Helper()
		status, body := f.call("live", q)
		if status != 200 || json.Unmarshal([]byte(body), &l) != nil {
			t.Fatalf("%d %s", status, body)
		}
		return l
	}
	s.run.set("stopped", "secret note")
	owner, member := s.user(ownerID, true), s.user(memberID, true)
	all := api.Watch{Guild: "1", Music: true, Presence: true, Log: new(0)}
	s.run.log("a line")
	l := live(owner, all)
	if l.Status == nil || l.Status.Note != "secret note" || l.Status.Address != tunnelURL || !l.Status.Features["music"] || l.Presence == nil || len(l.Log) != 1 || l.Music != nil {
		t.Errorf("owner: %+v", l)
	}
	m := live(member, all)
	if m.Status == nil || m.Status.Note != "" || m.Status.Address != "" || m.Presence != nil || m.Log != nil || m.LogNext != 0 {
		t.Errorf("a member sees too much: %+v", m)
	}
	// it waits until something is new
	all.Seen, all.Log = l.Seen, new(l.LogNext)
	got := make(chan api.Live)
	ask := func() { go func() { got <- live(owner, all) }() }
	ask()
	select {
	case l := <-got:
		t.Fatalf("answered without news: %+v", l)
	case <-time.After(300 * time.Millisecond):
	}
	begin := time.Now()
	s.run.log("another line")
	if l = <-got; len(l.Log) != 1 || l.Log[0] != "another line" || l.Status != nil || l.Presence != nil || time.Since(begin) > time.Second {
		t.Errorf("%+v after %v", l, time.Since(begin))
	}
	_ = s.run.start()
	waitState(t, s.run, "online")
	q := api.Watch{Guild: "1", Music: true}
	l = live(member, q)
	if l.Music == nil || l.Music.Volume != 100 {
		t.Fatalf("music: %+v", l)
	}
	// the position moves on by itself, that's no news; and whoever is logged out is told
	q.Seen = l.Seen
	refused := make(chan int)
	go func() { status, _ := member.call("live", q); refused <- status }()
	select {
	case status := <-refused:
		t.Fatalf("answered without news: %d", status)
	case <-time.After(1500 * time.Millisecond):
	}
	owner.call("logout_all", nil)
	if status := <-refused; status != http.StatusUnauthorized {
		t.Errorf("logged out: %d", status)
	}
}

func TestSecondStartGetsALink(t *testing.T) {
	s := open(t)
	_ = os.Mkdir("data", 0o755)
	_ = os.WriteFile(openFile, []byte("http://127.0.0.1:"+s.port+" wrong"), 0o600)
	if link := alreadyOpen(); link != "" {
		t.Errorf("a wrong key got %s", link)
	}
	_ = os.WriteFile(openFile, []byte("http://127.0.0.1:"+s.port+" the key"), 0o600)
	link := alreadyOpen()
	if status, body := (from{s: s}).login(code(link)).call("hello", nil); status != 200 || !strings.Contains(body, `"local":true`) {
		t.Errorf("%s: %d %s", link, status, body)
	}
	for name, f := range map[string]from{
		"the tunnel": {s: s, tunnel: true, headers: map[string]string{"X-Key": "the key"}},
		"a proxy":    {s: s, headers: map[string]string{"X-Key": "the key", "Cf-Connecting-Ip": "1.1.1.1"}},
	} {
		if resp := f.do("POST", "/local-link", ""); resp.StatusCode != 403 {
			t.Errorf("%s gets a link: %d", name, resp.StatusCode)
		}
	}
}

func TestDiscordLogin(t *testing.T) {
	s := open(t)
	me := memberID
	discord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		switch {
		case r.URL.Path == "/oauth2/token" && id == "123456789012345678" && secret == "client secret" && r.FormValue("code") == "good" && r.FormValue("redirect_uri") == "https://bot.example/login/back":
			_, _ = io.WriteString(w, `{"access_token":"abc"}`)
		case r.URL.Path == "/users/@me" && r.Header.Get("Authorization") == "Bearer abc":
			_, _ = io.WriteString(w, `{"id":"`+me+`","username":"alice"}`)
		default:
			w.WriteHeader(400)
		}
	}))
	defer discord.Close()
	discordAPI = discord.URL
	visit := func(path string, cookies ...*http.Cookie) *http.Response {
		f := from{s: s, headers: map[string]string{"Host": "bot.example"}}
		if len(cookies) > 0 {
			f.cookie = cookies[0]
		}
		return f.do("GET", path, "")
	}
	if resp := (from{s: s}).do("GET", "/login/discord", ""); resp.StatusCode != 404 {
		t.Errorf("without the settings: %d", resp.StatusCode)
	}
	raw, _ := os.ReadFile(configFile)
	_ = os.WriteFile(configFile, []byte(strings.Replace(string(raw), `"panel_url": ""`, `"panel_url": "https://bot.example/", "discord_client_secret": "client secret"`, 1)), 0o600)
	if resp := (from{s: s}).do("GET", "/login/discord", ""); resp.StatusCode != 404 {
		t.Errorf("under another address: %d", resp.StatusCode)
	}
	resp := visit("/login/discord")
	to, _ := url.Parse(resp.Header.Get("Location"))
	state := resp.Cookies()[0]
	if to.Host != "discord.com" || to.Query().Get("state") != state.Value || to.Query().Get("scope") != "identify" || !state.HttpOnly || !state.Secure || strings.Contains(to.String(), "secret") {
		t.Fatalf("%s %+v", to, state)
	}
	for name, resp := range map[string]*http.Response{
		"no state":    visit("/login/back?code=good"),
		"wrong state": visit("/login/back?code=good&state=x", state),
		"empty state": visit("/login/back?code=good&state=", &http.Cookie{Name: stateCookie, Value: ""}),
		"wrong code":  visit("/login/back?code=bad&state="+state.Value, state),
	} {
		if resp.Header.Get("Location") != "/#error" || len(resp.Cookies()) != 1 {
			t.Errorf("%s: %v", name, resp.Header)
		}
	}
	for id, owner := range map[string]string{memberID: `"owner":false`, ownerID: `"owner":true`} {
		me = id
		resp = visit("/login/back?code=good&state="+state.Value, state)
		if resp.Header.Get("Location") != "/" || len(resp.Cookies()) != 2 {
			t.Fatalf("%v", resp.Header)
		}
		f := from{s: s, cookie: resp.Cookies()[1], headers: map[string]string{"Host": "bot.example"}}
		if _, body := f.call("hello", nil); !strings.Contains(body, owner) || !strings.Contains(body, `"local":false`) {
			t.Errorf("%s: %s", id, body)
		}
	}
}

func TestPresence(t *testing.T) {
	s := open(t)
	here := s.here()
	change := func(want int, part string, r api.Request) {
		t.Helper()
		if status, body := here.call("presence", r); status != want || !strings.Contains(body, part) {
			t.Errorf("%s: %d %s", r.Action, status, body)
		}
	}
	apply := func(link string) api.Request {
		return api.Request{Action: "apply", Status: "idle", Kind: "streaming", Text: "Hi", Link: link}
	}
	change(400, "Twitch or YouTube", apply("https://evil.example/x"))
	change(200, "when it's online", apply("twitch.tv/x"))
	change(400, "tart the bot", api.Request{Action: "next"})
	p, err := s.presence(t.Context())
	if err != nil || p.Status != "idle" || p.Activity.Link != "https://www.twitch.tv/x" || p.Now != nil || p.Bot != nil || len(p.Variables) == 0 {
		t.Errorf("while off: %+v %v", p, err)
	}
	seen := func(line string) func() bool { return func() bool { return strings.Contains(logText(s.run), line) } }
	_ = s.run.start()
	waitFor(t, s.run, "told at login", seen("presence reload false"))
	change(200, "saved and applied", apply("twitch.tv/y"))
	waitFor(t, s.run, "told about the change", seen("presence reload true"))
	change(200, "ok next", api.Request{Action: "next"})
	if p, _ := s.presence(t.Context()); p.Now == nil || p.Now.NextIn != 7 || p.Bot == nil || p.Bot.Name != "Potato" {
		t.Errorf("while on: %+v", p)
	}
	s.run.stop()
	for paused, want := range map[string]bool{"": true, "1": false} {
		t.Setenv("FAKE_PAUSED", paused)
		c := presence.Default()
		c.Rotation.Enabled = true
		if err := presence.Save(presence.File, c); err != nil {
			t.Fatal(err)
		}
		_ = s.run.start()
		waitState(t, s.run, "online")
		if _, body := here.call("presence", apply("twitch.tv/y")); strings.Contains(body, "rotation continues") != want {
			t.Errorf("paused %q: %s", paused, body)
		}
		s.run.stop()
	}
	if p, _ := s.presence(context.Background()); p.Now != nil || p.Bot == nil || p.Bot.Name != "Potato" {
		t.Errorf("forgot the bot: %+v", p)
	}
	_ = os.WriteFile("data/presence.json", []byte("{broken"), 0o600)
	change(400, "mistake", api.Request{Action: "reset"})
}
