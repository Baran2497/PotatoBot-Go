package main

// Who's logged in. Nobody has a password: a link with a random code is made by
// /panel in Discord, or by this program for the person at its computer. The code
// works once, and is swapped for a cookie.
//
// Codes and cookies are only kept in memory, and only as hashes.

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"potatobot/internal/api"
)

const (
	codeTime    = 10 * time.Minute
	sessionTime = 12 * time.Hour
	maxSessions = 5 // for each person, then the oldest ends
)

type session struct {
	api.Login
	local   bool // made by the link this program showed on its own computer
	expires time.Time
}

type logins struct {
	mu       sync.Mutex
	codes    map[[32]byte]session
	sessions map[[32]byte]session
}

func newLogins() *logins {
	return &logins{codes: map[[32]byte]session{}, sessions: map[[32]byte]session{}}
}

func hash(s string) [32]byte { return sha256.Sum256([]byte(s)) }

// cleanLocked forgets what has expired, and what drop says.
func cleanLocked(m map[[32]byte]session, drop func(session) bool) {
	for k, s := range m {
		if !time.Now().Before(s.expires) || drop(s) {
			delete(m, k)
		}
	}
}

// addCode makes l.Code work once. Someone's earlier code stops working.
func (l *logins) addCode(login api.Login, local bool) {
	if len(login.Code) < 20 || !local && login.User == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cleanLocked(l.codes, func(s session) bool { return s.local == local && s.User == login.User })
	code := login.Code
	login.Code = ""
	l.codes[hash(code)] = session{login, local, time.Now().Add(codeTime)}
}

// localCode is a new code for whoever sits at this computer.
func (l *logins) localCode() string {
	code := rand.Text()
	l.addCode(api.Login{Code: code, Name: "you"}, true)
	return code
}

// login swaps a code for a new session's secret.
func (l *logins) login(code string, isLocal bool) (string, error) {
	l.mu.Lock()
	s, ok := l.codes[hash(code)]
	if ok && s.local && !isLocal { // don't use it up: it's still good where it belongs
		l.mu.Unlock()
		return "", errors.New("this link only works on the computer the bot runs on. Use /panel in Discord here")
	}
	delete(l.codes, hash(code))
	l.mu.Unlock()
	if !ok || !time.Now().Before(s.expires) {
		return "", errors.New("this link has expired or was already used. Get a new one with /panel in Discord")
	}
	return l.start(s), nil
}

func (l *logins) start(s session) string {
	secret := rand.Text() + rand.Text()
	s.expires = time.Now().Add(sessionTime)
	l.mu.Lock()
	defer l.mu.Unlock()
	mine, oldest := 0, s.expires
	for _, o := range l.sessions {
		if o.User == s.User && o.local == s.local {
			mine++
			if o.expires.Before(oldest) {
				oldest = o.expires
			}
		}
	}
	cleanLocked(l.sessions, func(o session) bool {
		return mine >= maxSessions && o.User == s.User && o.local == s.local && !o.expires.After(oldest)
	})
	l.sessions[hash(secret)] = s
	return secret
}

func (l *logins) get(secret string) *session {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.sessions[hash(secret)]
	if !ok || !time.Now().Before(s.expires) {
		return nil
	}
	return &s
}

// end logs one session out, or everyone except it.
func (l *logins) end(secret string, others bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !others {
		delete(l.sessions, hash(secret))
		return
	}
	for k := range l.sessions {
		if k != hash(secret) {
			delete(l.sessions, k)
		}
	}
	clear(l.codes)
}

/* ---------------- cookies ---------------- */

// cookie is the session cookie's name. On https the browser itself guarantees
// that it's only sent there. On this computer every port shares its cookies, so
// the name has the port.
func (s *site) cookie(r *http.Request) string {
	if s.isHTTPS(r) {
		return "__Host-session"
	}
	return "session_" + s.port
}

func (s *site) setCookie(w http.ResponseWriter, r *http.Request, secret string) {
	c := &http.Cookie{Name: s.cookie(r), Value: secret, Path: "/", MaxAge: int(sessionTime.Seconds()),
		HttpOnly: true, Secure: s.isHTTPS(r), SameSite: http.SameSiteStrictMode}
	if secret == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *site) session(r *http.Request) (*session, string) {
	c, err := r.Cookie(s.cookie(r))
	if err != nil {
		return nil, ""
	}
	sess := s.logins.get(c.Value)
	if sess != nil && sess.local && !s.isLocal(r) {
		return nil, ""
	}
	return sess, c.Value
}

/* ---------------- limits ---------------- */

// limits slows down whoever asks too much.
type limits struct {
	mu      sync.Mutex
	used    map[string]*usage
	cleaned time.Time
}

type usage struct {
	left float64
	at   time.Time
}

// allow is true at most perMinute times a minute for each key; a third of those
// may come at once.
func (l *limits) allow(key string, perMinute float64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now, most := time.Now(), max(perMinute/3, 1)
	if len(l.used) > 5000 && now.Sub(l.cleaned) > 10*time.Second { // everything older than a minute is full again
		l.cleaned = now
		for k, u := range l.used {
			if now.Sub(u.at) > time.Minute {
				delete(l.used, k)
			}
		}
	}
	u := l.used[key]
	if u == nil {
		u = &usage{most, now}
		l.used[key] = u
	}
	u.left = min(most, u.left+now.Sub(u.at).Minutes()*perMinute)
	u.at = now
	if u.left < 1 {
		return false
	}
	u.left--
	return true
}

/* ---------------- Log in with Discord ---------------- */

// It's only there with a fixed address (panel_url) and discord_client_secret in
// config.json: Discord has to know the address beforehand.

const stateCookie = "__Host-state"

var discordAPI = "https://discord.com/api" // replaced in tests

func (s *site) discordLogin(r *http.Request) (id, secret, back string, ok bool) {
	c := settings()
	id, secret = appID(c.Token), c.DiscordClientSecret
	u, err := url.Parse(c.PanelURL)
	ok = err == nil && u.Scheme == "https" && u.Host == r.Host && id != "" && secret != ""
	return id, secret, c.PanelURL + "/login/back", ok
}

func (s *site) toDiscord(w http.ResponseWriter, r *http.Request) {
	id, _, back, ok := s.discordLogin(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	state := rand.Text()
	// Lax, because Discord sends the browser back to us
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: state, Path: "/", MaxAge: 600, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "https://discord.com/oauth2/authorize?"+url.Values{"client_id": {id}, "redirect_uri": {back},
		"response_type": {"code"}, "scope": {"identify"}, "state": {state}}.Encode(), http.StatusSeeOther)
}

func (s *site) fromDiscord(w http.ResponseWriter, r *http.Request) {
	id, secret, back, ok := s.discordLogin(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	state, err := r.Cookie(stateCookie)
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true})
	q := r.URL.Query()
	if err != nil || state.Value == "" || q.Get("state") != state.Value || !s.limits.allow("login "+s.address(r), 30) {
		http.Redirect(w, r, "/#error", http.StatusSeeOther)
		return
	}
	user, name, err := discordUser(id, secret, back, q.Get("code"))
	if err != nil {
		s.run.log("Log in with Discord failed: " + err.Error())
		http.Redirect(w, r, "/#error", http.StatusSeeOther)
		return
	}
	s.setCookie(w, r, s.logins.start(session{Login: api.Login{User: user, Name: name}}))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// discordUser asks Discord who the code belongs to.
func discordUser(id, secret, back, code string) (user, name string, err error) {
	client := &http.Client{Timeout: 10 * time.Second}
	ask := func(req *http.Request, out any) error {
		resp, err := client.Do(req)
		if err != nil {
			return errors.New("couldn't reach Discord")
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("Discord answered %s", resp.Status)
		}
		return json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(out)
	}
	req, err := http.NewRequest("POST", discordAPI+"/oauth2/token", strings.NewReader(url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {back}}.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(id, secret)
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := ask(req, &token); err != nil {
		return "", "", err
	}
	if req, err = http.NewRequest("GET", discordAPI+"/users/@me", nil); err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	var u struct {
		ID         string `json:"id"`
		Username   string `json:"username"`
		GlobalName string `json:"global_name"`
	}
	if err := ask(req, &u); err != nil {
		return "", "", err
	}
	if !idRe.MatchString(u.ID) {
		return "", "", errors.New("Discord didn't say who it is")
	}
	return u.ID, cmp.Or(u.GlobalName, u.Username), nil
}
