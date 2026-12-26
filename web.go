package main

// Web music panel: a small website the bot hosts itself. People get a personal
// login link with /panel; it holds a signed token (server + user + expiry,
// HMAC-SHA256). With panel_tunnel on and cloudflared installed, a free
// Cloudflare tunnel makes the panel reachable from anywhere.

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

const linkHours = 12

//go:embed assets/panel.html
var panelHTML []byte

func LoadSecret(path string) []byte {
	if raw, err := os.ReadFile(path); err == nil {
		if b, err := hex.DecodeString(strings.TrimSpace(string(raw))); err == nil && len(b) >= 32 {
			return b
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		log.Fatalf("no secure random source: %v", err)
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		log.Printf("Could not save %s: %v (panel links will stop working after a restart)", path, err)
	}
	return key
}

func (b *Bot) sign(payload string) string {
	m := hmac.New(sha256.New, b.panelSecret)
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

func (b *Bot) BaseURL() string {
	b.panelMu.Lock()
	defer b.panelMu.Unlock()
	if b.panelURL == "" {
		return fmt.Sprintf("http://localhost:%d", b.Cfg.PanelPort)
	}
	return b.panelURL
}

// PanelLink is a personal login link for `user` on `guild`, valid for linkHours.
func (b *Bot) PanelLink(guild, user snowflake.ID) string {
	payload := fmt.Sprintf("%d.%d.%d", guild, user, time.Now().Add(linkHours*time.Hour).Unix())
	return fmt.Sprintf("%s/#t=%s.%s", b.BaseURL(), payload, b.sign(payload))
}

func (b *Bot) PanelEmbed(link string) discord.Embed {
	extra := ""
	if strings.Contains(link, "://localhost") {
		extra = "\n\n*The panel only works on the computer running the bot right now. To use it from anywhere, install `cloudflared` (see the readme).*"
	}
	return b.Embed(fmt.Sprintf("🎛️ **[Open the music panel](%s)**\n\nSearch for songs, paste links and control the queue from your browser.\n"+
		"This link is just for you and works for %d hours, so don't share it.%s", link, linkHours, extra)).WithTitle("Music panel")
}

type auth struct {
	guild, user snowflake.ID
	expires     int64
}

type apiErr struct {
	code int
	msg  string
}

func (e apiErr) Error() string { return e.msg }

func unauthorized(m string) error { return apiErr{http.StatusUnauthorized, m} }

func (b *Bot) verify(r *http.Request) (auth, error) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return auth{}, unauthorized("Missing login. Open the panel with the link from /panel.")
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 4 {
		return auth{}, unauthorized("Bad link.")
	}
	sig, err := hex.DecodeString(parts[3])
	if err != nil {
		return auth{}, unauthorized("Bad link.")
	}
	want, _ := hex.DecodeString(b.sign(strings.Join(parts[:3], ".")))
	if !hmac.Equal(sig, want) {
		return auth{}, unauthorized("This link isn't valid. Get a new one with /panel.")
	}
	exp, err1 := strconv.ParseInt(parts[2], 10, 64)
	g, err2 := snowflake.Parse(parts[0])
	u, err3 := snowflake.Parse(parts[1])
	if err1 != nil || err2 != nil || err3 != nil || g == 0 || u == 0 {
		return auth{}, unauthorized("Bad link.")
	}
	if exp < time.Now().Unix() {
		return auth{}, unauthorized("This link has expired. Get a new one with /panel.")
	}
	return auth{g, u, exp}, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	var ae apiErr
	if errors.As(err, &ae) {
		code = ae.code
	}
	writeJSON(w, code, map[string]any{"ok": false, "message": err.Error()})
}

func (b *Bot) userName(guild, user snowflake.ID) string {
	if m, ok := b.Client.Caches.Member(guild, user); ok {
		return MemberName(m)
	}
	return "web panel"
}

func (b *Bot) apiState(w http.ResponseWriter, r *http.Request) {
	a, err := b.verify(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	g, ok := b.Client.Caches.Guild(a.guild)
	if !ok {
		writeErr(w, apiErr{http.StatusNotFound, "I'm not in that server anymore."})
		return
	}
	type vc struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Listeners int    `json:"listeners"`
		pos       int
	}
	var chans []vc
	for ch := range b.Client.Caches.ChannelsForGuild(a.guild) {
		if t := ch.Type(); t == discord.ChannelTypeGuildVoice || t == discord.ChannelTypeGuildStageVoice {
			n := 0
			for vs := range b.Client.Caches.VoiceStates(a.guild) {
				if vs.ChannelID != nil && *vs.ChannelID == ch.ID() {
					n++
				}
			}
			chans = append(chans, vc{ch.ID().String(), ch.Name(), n, ch.Position()})
		}
	}
	sort.Slice(chans, func(i, j int) bool { return chans[i].pos < chans[j].pos })
	if len(chans) > 100 {
		chans = chans[:100]
	}
	var icon, yours *string
	if u := g.IconURL(); u != nil {
		icon = u
	}
	if ch := b.UserVoiceChannel(a.guild, a.user); ch != 0 {
		yours = ptr(ch.String())
	}
	writeJSON(w, 200, map[string]any{
		"guild_name": g.Name, "guild_icon": icon, "user_name": b.userName(a.guild, a.user),
		"your_channel": yours, "voice_channels": chans, "player": b.Snapshot(a.guild), "expires": a.expires,
	})
}

func (b *Bot) apiSearch(w http.ResponseWriter, r *http.Request) {
	if _, err := b.verify(r); err != nil {
		writeErr(w, err)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" || len(q) > 200 {
		writeJSON(w, 200, []any{})
		return
	}
	res, err := Search(q, 6)
	if err != nil {
		writeErr(w, err)
		return
	}
	if res == nil {
		res = []*TrackInfo{}
	}
	writeJSON(w, 200, res)
}

func (b *Bot) apiPlay(w http.ResponseWriter, r *http.Request) {
	a, err := b.verify(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		Query   string  `json:"query"`
		Channel *string `json:"channel"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || len(body.Query) > 500 {
		writeErr(w, errors.New("bad request"))
		return
	}
	var ch snowflake.ID
	if body.Channel != nil && *body.Channel != "" {
		id, err := snowflake.Parse(*body.Channel)
		gc, ok := b.Client.Caches.Channel(id)
		if err != nil || !ok || gc.GuildID() != a.guild ||
			(gc.Type() != discord.ChannelTypeGuildVoice && gc.Type() != discord.ChannelTypeGuildStageVoice) {
			writeErr(w, errors.New("that voice channel doesn't exist"))
			return
		}
		ch = id
	}
	msg, err := b.Play(a.guild, a.user, b.userName(a.guild, a.user)+" (web)", 0, ch, body.Query)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

func (b *Bot) apiAction(w http.ResponseWriter, r *http.Request) {
	a, err := b.verify(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		Action string `json:"action"`
		Value  *int   `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeErr(w, errors.New("bad request"))
		return
	}
	val := 0
	if body.Value != nil {
		val = *body.Value
	}
	var msg string
	switch body.Action {
	case "skip":
		msg, err = b.Skip(a.guild)
	case "pause":
		msg, err = b.Pause(a.guild)
	case "resume":
		msg, err = b.Resume(a.guild)
	case "stop":
		msg, err = b.Stop(a.guild)
	case "leave":
		msg, err = b.Leave(a.guild)
	case "shuffle":
		msg, err = b.Shuffle(a.guild)
	case "volume":
		if body.Value == nil {
			val = 100
		}
		msg, err = b.SetVolume(a.guild, val)
	case "remove":
		msg, err = b.Remove(a.guild, val)
	default:
		err = errors.New("unknown action")
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

// PanelRunning: is the panel's web server up?
func (b *Bot) PanelRunning() bool {
	b.panelMu.Lock()
	defer b.panelMu.Unlock()
	return b.panelAddr != ""
}

// StartPanel starts the web server; it runs until the bot stops. If the port
// is taken the panel stays off (and StartTunnel won't open a tunnel to it).
func (b *Bot) StartPanel() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, _ = w.Write(panelHTML)
	})
	mux.HandleFunc("GET /api/state", b.apiState)
	mux.HandleFunc("GET /api/search", b.apiSearch)
	mux.HandleFunc("POST /api/play", b.apiPlay)
	mux.HandleFunc("POST /api/action", b.apiAction)
	addr := net.JoinHostPort(b.Cfg.PanelBind, strconv.Itoa(b.Cfg.PanelPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Printf("Music panel disabled: couldn't use %s (%v). Change panel_port in config.json.", addr, err)
		return
	}
	b.panelMu.Lock()
	b.panelAddr = localAddr(ln.Addr())
	b.panelMu.Unlock()
	log.Printf("🎛️  Music panel running on http://%s", b.panelAddr)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		err := srv.Serve(ln)
		log.Printf("Music panel stopped: %v", err)
		b.panelMu.Lock()
		b.panelAddr = ""
		b.panelMu.Unlock()
	}()
}

// localAddr is how this computer reaches a listener (0.0.0.0 means "every address").
func localAddr(a net.Addr) string {
	t := a.(*net.TCPAddr)
	if t.IP.IsUnspecified() {
		return fmt.Sprintf("127.0.0.1:%d", t.Port)
	}
	return t.String()
}

var tunnelOnce sync.Once

// StartTunnel opens a free Cloudflare quick tunnel to the panel (once) and uses
// its https://….trycloudflare.com address for panel links.
func (b *Bot) StartTunnel(ctx context.Context) {
	b.panelMu.Lock()
	local := b.panelAddr
	b.panelMu.Unlock()
	// no panel: whatever else uses that port must not end up on the internet
	if !b.Cfg.Tunnel() || b.Cfg.PanelURL != "" || local == "" {
		return
	}
	tunnelOnce.Do(func() {
		go func() {
			cmd := exec.CommandContext(ctx, "cloudflared", "tunnel", "--no-autoupdate", "--url", "http://"+local)
			stderr, err := cmd.StderrPipe()
			if err == nil {
				err = cmd.Start()
			}
			if err != nil {
				log.Print("Tip: install cloudflared (run the installer) so the music panel works from anywhere.")
				return
			}
			sc := bufio.NewScanner(stderr)
			for sc.Scan() {
				line := sc.Text()
				if i := strings.Index(line, "https://"); i >= 0 {
					u := strings.FieldsFunc(line[i:], func(r rune) bool { return r == ' ' || r == '|' || r == '\t' })[0]
					if strings.HasSuffix(u, ".trycloudflare.com") {
						b.panelMu.Lock()
						b.panelURL = u
						b.panelMu.Unlock()
						log.Printf("🌍 Music panel online at %s", u)
					}
				}
			}
			_ = cmd.Wait()
			log.Print("Cloudflare tunnel closed; panel links now only work on this computer.")
			b.panelMu.Lock()
			b.panelURL = b.Cfg.PanelURL
			b.panelMu.Unlock()
		}()
	})
}
