package main

// The dashboard's web server. Every call is checked here, whatever the page
// shows: who is asking (login.go), whether they may (api.Ops), where the request
// comes from, and how often.

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"potatobot/internal/api"
	"potatobot/web"
)

const (
	liveTime = 25 * time.Second // how long a live call waits for something new
	maxBody  = 16 << 10
)

type site struct {
	port   string // where this computer reaches it
	run    *runner
	tunnel *tunnel
	logins *logins
	limits limits
	key    string // lets a second start of this program ask for a login link
	quit   func()

	presenceMu sync.Mutex // for changes to the presence file

	waitingMu sync.Mutex
	waiting   map[string]int // live calls of each session
}

func newSite(port string, run *runner, tunnel *tunnel, quit func()) *site {
	s := &site{port: port, run: run, tunnel: tunnel, logins: newLogins(), limits: limits{used: map[string]*usage{}}, quit: quit, waiting: map[string]int{}}
	run.onLogin = func(l api.Login) { s.logins.addCode(l, false) }
	run.onOnline = s.botOnline
	tunnel.changed = func() { s.tellAddress(); run.changed() }
	return s
}

// botOnline is called each time the bot has logged in.
func (s *site) botOnline() {
	s.tellAddress()
	// something may have been changed after the bot read its settings
	_, _ = s.askPresence(context.Background(), "reload", false)
	s.openTunnel()
}

// openTunnel opens or closes the dashboard to the internet, like the settings say.
func (s *site) openTunnel() {
	c := settings()
	s.tunnel.want(s.run.wasOnline() && c.Tunnel() && c.PanelURL == "" && c.On("dashboard"))
}

// publicAddress is where the dashboard is on the internet, "" = nowhere.
func (s *site) publicAddress() string {
	return cmp.Or(settings().PanelURL, s.tunnel.address())
}

func (s *site) tellAddress() {
	_, _ = s.run.ask(context.Background(), api.Envelope{Op: "site", Request: api.Request{Text: cmp.Or(s.publicAddress(), "http://localhost:"+s.port)}})
}

/* ---------------- where a request comes from ---------------- */

// proxied: someone else's address is in the headers, so a proxy sent this.
func proxied(r *http.Request) bool {
	for _, h := range []string{"Cf-Connecting-Ip", "Cf-Ray", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Forwarded", "Via"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

// viaTunnel: the tunnel has a port of its own, so its requests can't pretend to
// be from this computer, although they come from 127.0.0.1 too.
func (s *site) viaTunnel(r *http.Request) bool {
	a, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	return a != nil && a.String() == s.tunnel.local()
}

// isLocal: did somebody at this computer send this? It takes all of it: the
// right port, a connection from this computer, its own name, and no proxy.
func (s *site) isLocal(r *http.Request) bool {
	from, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(from)
	return err == nil && ip != nil && ip.IsLoopback() && !s.viaTunnel(r) && !proxied(r) && s.localHost(r.Host)
}

func (s *site) localHost(host string) bool {
	return host == "127.0.0.1:"+s.port || host == "localhost:"+s.port
}

// knownHost: other websites can point their own name at our address, so only
// answer to our names.
func (s *site) knownHost(r *http.Request) bool {
	if s.viaTunnel(r) {
		return "https://"+r.Host == s.tunnel.address()
	}
	if s.localHost(r.Host) {
		return true
	}
	c := settings()
	if u, err := url.Parse(c.PanelURL); err == nil && u.Host != "" && u.Host == r.Host {
		return true
	}
	// opened wider on purpose (panel_bind): also by number, which can't be somebody's website
	host, port, err := net.SplitHostPort(r.Host)
	return err == nil && port == s.port && net.ParseIP(host) != nil && !net.ParseIP(c.PanelBind).IsLoopback()
}

func (s *site) isHTTPS(r *http.Request) bool {
	return s.viaTunnel(r) || settings().PanelURL == "https://"+r.Host
}

// address is who to count a login attempt for.
func (s *site) address(r *http.Request) string {
	from, _, _ := net.SplitHostPort(r.RemoteAddr)
	if s.viaTunnel(r) {
		from = r.Header.Get("Cf-Connecting-Ip") // set by Cloudflare, visitors can't
	} else if f := strings.Split(r.Header.Get("X-Forwarded-For"), ","); f[len(f)-1] != "" && settings().PanelURL != "" { // your own proxy adds the last one
		from = strings.TrimSpace(f[len(f)-1])
	}
	if ip, err := netip.ParseAddr(from); err == nil && ip.Unmap().Is6() { // one connection has a whole /64 of them
		block, _ := ip.WithZone("").Prefix(64)
		return block.String()
	}
	return from
}

/* ---------------- requests ---------------- */

var bodyTime = 10 * time.Second // to send a request's text; shorter in tests

type httpError struct {
	code int
	text string
}

func (e httpError) Error() string { return e.text }

var (
	errLogin  = httpError{http.StatusUnauthorized, "You're not logged in, or your login has expired."}
	errTooFew = httpError{http.StatusTooManyRequests, "That's a bit too fast. Wait a moment and try again."}
)

func (s *site) handler() http.Handler {
	files, policy := pages()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", files)
	mux.HandleFunc("POST /api/{op}", s.api)
	mux.HandleFunc("GET /login/discord", s.toDiscord)
	mux.HandleFunc("GET /login/back", s.fromDiscord)
	// for a second start of this program, see alreadyOpen
	mux.HandleFunc("POST /local-link", func(w http.ResponseWriter, r *http.Request) {
		if !s.isLocal(r) || hash(r.Header.Get("X-Key")) != hash(s.key) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, s.localLink())
	})
	sameSite := http.NewCrossOriginProtection().Handler(mux) // no other website can send us something
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.knownHost(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if s.isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if r.ContentLength != 0 { // also when nobody reads it; api lifts this again
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTime))
		}
		sameSite.ServeHTTP(w, r)
	})
}

// server has time limits, so slow or silent visitors can't use up all connections.
func (s *site) server() *http.Server {
	return &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10,
		WriteTimeout: 6 * time.Minute} // the bot has 5 minutes to answer
}

func (s *site) localLink() string {
	return "http://127.0.0.1:" + s.port + "/#login=" + s.logins.localCode()
}

func (s *site) api(w http.ResponseWriter, r *http.Request) {
	v, err := s.answer(w, r)
	code := http.StatusOK
	if err != nil {
		code = http.StatusBadRequest
		var e httpError
		if errors.As(err, &e) {
			code = e.code
		}
		text := err.Error()
		first, size := utf8.DecodeRuneInString(text)
		v = map[string]string{"error": string(unicode.ToUpper(first)) + text[size:]}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// caller is who sent a request, and what they may do.
type caller struct {
	*session
	secret string
	owner  bool
	here   bool // sitting at this computer
}

func (s *site) caller(r *http.Request) *caller {
	sess, secret := s.session(r)
	if sess == nil {
		return nil
	}
	// the owner is looked up each time: whoever isn't anymore loses it at once
	c := settings()
	owner := sess.local || sess.User != "" && sess.User == string(c.OwnerID)
	if !owner && !c.On("dashboard") {
		return nil // it isn't there for members anymore
	}
	return &caller{sess, secret, owner, sess.local}
}

func (s *site) answer(w http.ResponseWriter, r *http.Request) (any, error) {
	name := r.PathValue("op")
	op, ok := api.Ops[name]
	if !ok {
		return nil, httpError{http.StatusNotFound, "unknown request"}
	}
	c := s.caller(r)
	switch {
	case op.Access == api.Anyone:
	case c == nil:
		return nil, errLogin
	case op.Access == api.Owner && !c.owner:
		return nil, httpError{http.StatusForbidden, "only the bot's owner can do this"}
	case op.Access == api.Local && !c.here:
		return nil, httpError{http.StatusForbidden, "this only works on the computer the bot runs on"}
	}
	if !s.within(name, c, r) {
		return nil, errTooFew
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		return nil, httpError{http.StatusRequestEntityTooLarge, "that's too much text"}
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{}) // the answer may take longer than bodyTime
	read := func(v any) error {
		if len(body) > 0 && json.Unmarshal(body, v) != nil {
			return errors.New("bad request")
		}
		return nil
	}
	switch name {
	case "live":
		var q api.Watch
		if err := read(&q); err != nil {
			return nil, err
		}
		return s.live(r, c, q)
	case "save":
		var q api.Change
		if err := read(&q); err != nil {
			return nil, err
		}
		if (q.Token != nil || q.OwnerID != nil) && !c.here {
			return nil, httpError{http.StatusForbidden, "the token and the owner can only be changed on the computer the bot runs on"}
		}
		return s.save(q)
	}
	var q api.Request
	if err := read(&q); err != nil {
		return nil, err
	}
	if op.Bot {
		defer s.run.changed()
		return s.run.ask(r.Context(), api.Envelope{Op: name, User: s.user(c), Owner: c.owner, Request: q})
	}
	switch name {
	case "hello":
		return s.hello(r, c), nil
	case "login":
		secret, err := s.logins.login(q.Code, s.isLocal(r))
		if err != nil {
			return nil, err
		}
		s.setCookie(w, r, secret)
		return api.Reply{Text: "You're logged in."}, nil
	case "logout":
		s.logins.end(c.secret, false)
		s.setCookie(w, r, "")
		return api.Reply{Text: "You're logged out."}, nil
	case "logout_all":
		s.logins.end(c.secret, true)
		s.run.changed()
		return api.Reply{Text: "Everyone else is logged out."}, nil
	case "setup":
		return s.setup(), nil
	case "presence":
		return s.changePresence(r.Context(), q)
	case "start":
		if settings().Token == "" {
			return nil, errors.New("add your bot token first")
		}
		return api.Reply{Text: "The bot is starting."}, s.run.start()
	case "stop":
		s.run.stop()
		return api.Reply{Text: "The bot is stopped."}, nil
	case "install":
		return api.Reply{Text: "Installing. This can take a few minutes."}, s.run.install()
	case "quit":
		if s.run.installing() {
			return nil, errors.New("wait until the installation is finished")
		}
		time.AfterFunc(300*time.Millisecond, s.quit)
		return api.Reply{Text: "Closed."}, nil
	}
	return nil, errors.New("unknown request")
}

// user is who the bot sees. Whoever sits at the computer is the owner.
func (s *site) user(c *caller) string {
	if c.local {
		return string(settings().OwnerID)
	}
	return c.User
}

// within counts a call. Searching and playing start other programs, so there's
// less of that.
func (s *site) within(op string, c *caller, r *http.Request) bool {
	who := s.address(r)
	if c != nil {
		who = c.User + " " + c.Name
	}
	switch op {
	case "login":
		return s.limits.allow("login "+s.address(r), 30)
	case "search", "play":
		return s.limits.allow(op+" "+who, 40)
	case "live", "hello":
		return s.limits.allow(op+" "+who, 240)
	}
	return s.limits.allow("call "+who, 240)
}

func (s *site) hello(r *http.Request, c *caller) api.Hello {
	b := settings().Brand
	_, _, _, discord := s.discordLogin(r)
	h := api.Hello{Name: b.Name, Emoji: b.Emoji, Link: b.Link, DiscordLogin: discord}
	if c != nil {
		h.Me = &api.Me{Name: c.Name, Guild: c.Guild, Owner: c.owner, Local: c.here}
	}
	return h
}

/* ---------------- live ---------------- */

// live answers as soon as something differs from what the page has seen.
//
// It's a call that waits, not a stream of events: Cloudflare's free addresses
// don't pass those on.
func (s *site) live(r *http.Request, c *caller, q api.Watch) (any, error) {
	const most = 6 // a browser has no more connections either
	secret := c.secret
	s.waitingMu.Lock()
	full := s.waiting[secret] >= most
	if !full {
		s.waiting[secret]++
	}
	s.waitingMu.Unlock()
	if full {
		return nil, errTooFew
	}
	defer func() {
		s.waitingMu.Lock()
		defer s.waitingMu.Unlock()
		if s.waiting[secret]--; s.waiting[secret] == 0 {
			delete(s.waiting, secret)
		}
	}()
	end := time.After(liveTime)
	for {
		change := s.run.changes() // before looking, so nothing slips through
		if c = s.caller(r); c == nil {
			return nil, errLogin
		}
		out, news := s.look(r.Context(), c, q)
		if news {
			return out, nil
		}
		var tick <-chan time.Time
		if q.Music || q.Presence { // the bot doesn't tell about these by itself
			tick = time.After(time.Second)
		}
		select {
		case <-r.Context().Done():
			return nil, errors.New("closing")
		case <-end:
			return out, nil
		case <-tick:
		case <-change:
			time.Sleep(50 * time.Millisecond) // more may follow, like lines in the log
		}
	}
}

func (s *site) look(ctx context.Context, c *caller, q api.Watch) (out api.Live, news bool) {
	out.Seen = q.Seen
	// mark is a short name for v. Times that only tick on don't count.
	fresh := func(seen *string, v any) bool {
		raw, _ := json.Marshal(v)
		h := fnv.New64a()
		_, _ = h.Write(raw)
		mark := fmt.Sprintf("%x", h.Sum64())
		if mark == *seen {
			return false
		}
		*seen, news = mark, true
		return true
	}
	st := s.run.state()
	st.Features = features()
	if c.owner {
		st.Address = s.publicAddress()
	} else {
		st.Note = ""
	}
	if fresh(&out.Seen.Status, st) {
		out.Status = &st
	}
	if q.Music {
		var p api.Player
		raw, err := s.run.ask(ctx, api.Envelope{Op: "music", User: s.user(c), Owner: c.owner, Request: api.Request{Guild: q.Guild}})
		if err == nil && json.Unmarshal(raw, &p) == nil {
			still := p
			still.Position = 0
			if fresh(&out.Seen.Music, still) {
				out.Music = &p
			}
		} else {
			out.Seen.Music = "" // send it again when it's back
		}
	}
	if q.Presence && c.owner {
		if p, err := s.presence(ctx); err == nil {
			still := *p
			if p.Now != nil {
				still.Now = new(*p.Now)
				if still.Now.NextIn = 0; p.Now.Paused {
					still.Now.NextIn = p.Now.NextIn
				}
			}
			if fresh(&out.Seen.Presence, still) {
				out.Presence = p
			}
		}
	}
	if q.Log != nil && c.owner {
		out.Log, out.LogNext = s.run.logSince(*q.Log)
		news = news || out.LogNext != *q.Log
	}
	return out, news
}

/* ---------------- the pages ---------------- */

var inlineRe = regexp.MustCompile(`(?s)<script[^>]*>(.+?)</script>`)

// pages serves the website from web/dist, compressed once at the start. policy
// is what the browser may load: our own files, and pictures from the places
// covers and avatars come from.
func pages() (serve http.HandlerFunc, policy string) {
	type file struct {
		raw, zipped []byte
		kind        string
	}
	files := map[string]file{}
	kinds := map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".wasm": "application/wasm", ".svg": "image/svg+xml", ".txt": "text/plain; charset=utf-8"}
	scripts := ""
	err := fs.WalkDir(web.Files, "dist", func(p string, d fs.DirEntry, err error) error {
		kind := kinds[path.Ext(p)]
		if err != nil || d.IsDir() || kind == "" {
			return err
		}
		raw, err := web.Files.ReadFile(p)
		if err != nil {
			return err
		}
		var b bytes.Buffer
		z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
		_, _ = z.Write(raw)
		_ = z.Close()
		files["/"+strings.TrimPrefix(p, "dist/")] = file{raw, b.Bytes(), kind}
		if p == "dist/index.html" { // the few lines that load the page are in it
			for _, m := range inlineRe.FindAllSubmatch(raw, -1) {
				sum := sha256.Sum256(m[1])
				scripts += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
			}
		}
		return nil
	})
	if err != nil {
		log.Fatalf("The dashboard's files are damaged: %v", err)
	}
	policy = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'" + scripts + "; style-src 'self'; connect-src 'self'; " +
		"img-src 'self' https://cdn.discordapp.com https://*.ytimg.com https://*.googleusercontent.com https://*.ggpht.com https://*.sndcdn.com https://*.scdn.co https://*.spotifycdn.com; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if name == "/" {
			name = "/index.html"
		}
		f, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", f.kind)
		h.Set("Vary", "Accept-Encoding")
		if ext := path.Ext(name); ext != ".html" && ext != ".txt" { // the others have a new name whenever they change
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		body := f.raw
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			h.Set("Content-Encoding", "gzip")
			body = f.zipped
		}
		h.Set("Content-Length", fmt.Sprint(len(body)))
		_, _ = w.Write(body)
	}, policy
}
