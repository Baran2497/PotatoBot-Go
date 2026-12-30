// Package live shows the bot's presence (its status and activity) on Discord.
package live

// The bot's Discord presence: its online status and activity, the same in every
// server. The settings come from the dashboard (see internal/presence).
//
// One goroutine (Run) does all the timing and sending, so there can never be two
// rotation timers. Everything else only changes the state and wakes it up.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"

	"potatobot/internal/api"
	"potatobot/internal/core"
	"potatobot/internal/presence"
)

const version = "0.1.0-beta"

const (
	// Discord allows 5 presence updates in 20 seconds; a second more, because
	// they can arrive closer together than they were sent.
	presenceBurst  = 5
	presenceWindow = 21 * time.Second
	refreshEvery   = 30 * time.Second // how often changed variables are sent
	retryAfter     = 10 * time.Second
	guildsTimeout  = 30 * time.Second // servers can take a while to load, or be down
)

type shownPresence struct {
	Status string
	presence.Activity
}

type Presence struct {
	file string
	// replaced in tests
	send   func(context.Context, ...gateway.PresenceOpt) error
	values func() map[string]string

	bot      *core.Bot
	counts   func() (voice, playing int)
	lastPing atomic.Int64 // ms

	wake chan struct{}

	mu        sync.Mutex
	cfg       presence.Config
	connected bool
	guildsAt  time.Time // when to count on the servers being loaded
	preset    string    // the preset being shown, "" = the main presence
	last      string    // the preset shown most recently, where the rotation continues
	nextAt    time.Time // next rotation
	paused    time.Duration
	isPaused  bool
	sent      *shownPresence // what Discord shows now, nil = unknown
	login     *shownPresence // what the first login shows, nil after it
	sentAt    []time.Time    // recent updates, for the rate limit
	tryAt     time.Time      // not before this, after an error
	waiting   bool           // held back by the rate limit
	err       string
}

func New(b *core.Bot, counts func() (voice, playing int)) *Presence {
	p := newPresence(presence.File, nil, nil)
	p.bot, p.counts, p.send, p.values = b, counts, p.sendToDiscord, p.botValues
	return p
}

// Feature is always on: without a presence of its own, a bot is just online.
func (p *Presence) Feature() core.Feature {
	return core.Feature{Events: []bot.EventListener{
		bot.NewListenerFunc(func(*events.Ready) { p.Connected(true) }),
		bot.NewListenerFunc(func(*events.Resumed) { p.Connected(false) }),
		bot.NewListenerFunc(func(*events.GuildsReady) { p.GuildsLoaded() }),
		bot.NewListenerFunc(p.measurePing),
	}}
}

func newPresence(file string, send func(context.Context, ...gateway.PresenceOpt) error, values func() map[string]string) *Presence {
	p := &Presence{file: file, send: send, values: values, wake: make(chan struct{}, 1)}
	cfg, err := presence.Load(file)
	if err != nil {
		log.Printf("Presence: %v", err)
	}
	p.cfg = cfg
	if p.rotatingLocked() {
		p.advanceLocked(time.Now())
	}
	return p
}

func (p *Presence) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

/* ---------------- changes ---------------- */

// Reload takes over changed settings. show: display the main presence now, even
// if a preset was showing.
func (p *Presence) Reload(show bool) error {
	cfg, err := presence.Load(p.file)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now, was, old := time.Now(), p.rotatingLocked(), p.cfg.Rotation
	p.cfg = cfg
	is := p.rotatingLocked()
	if !is {
		p.isPaused = false
	}
	gone := p.preset != "" && !slices.ContainsFunc(cfg.Presets, func(x presence.Preset) bool { return x.ID == p.preset && (x.Enabled || !is) })
	switch {
	case show || !is && (was || gone):
		p.preset = ""
		p.restartLocked(now)
	case is && (!was || gone):
		p.advanceLocked(now)
	case cfg.Rotation.Interval != old.Interval:
		p.restartLocked(now)
	}
	p.poke()
	return nil
}

func (p *Presence) enabledLocked() []presence.Preset {
	var out []presence.Preset
	for _, x := range p.cfg.Presets {
		if x.Enabled {
			out = append(out, x)
		}
	}
	return out
}

func (p *Presence) rotatingLocked() bool {
	return p.cfg.Rotation.Enabled && len(p.enabledLocked()) > 0
}

// restartLocked starts the wait for the next rotation over.
func (p *Presence) restartLocked(now time.Time) {
	wait := time.Duration(p.cfg.Rotation.Interval) * time.Second
	p.nextAt = now.Add(wait)
	p.paused = wait
}

// advanceLocked shows the next enabled preset.
func (p *Presence) advanceLocked(now time.Time) bool {
	list := p.enabledLocked()
	if len(list) == 0 {
		return false
	}
	isLast := func(x presence.Preset) bool { return x.ID == p.last }
	var next presence.Preset
	if p.cfg.Rotation.Random {
		if len(list) > 1 { // not the same one twice in a row
			list = slices.DeleteFunc(list, isLast)
		}
		next = list[rand.IntN(len(list))]
	} else { // the first enabled one after it (from the start, if it's gone)
		all := p.cfg.Presets
		for i := slices.IndexFunc(all, isLast) + 1; !next.Enabled; i++ {
			next = all[i%len(all)]
		}
	}
	p.preset, p.last = next.ID, next.ID
	p.restartLocked(now)
	return true
}

// Next switches to the next preset by hand.
func (p *Presence) Next() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.advanceLocked(time.Now()) {
		return "", errors.New("add a preset (or enable one) first")
	}
	p.poke()
	_, name := p.currentLocked()
	return "Switched to “" + name + "”.", nil
}

// Pause holds the rotation, keeping the remaining time.
func (p *Presence) Pause(pause bool) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.rotatingLocked() {
		return "", errors.New("the rotation isn't on")
	}
	now := time.Now()
	if pause && !p.isPaused {
		p.paused = max(p.nextAt.Sub(now), 0)
	} else if !pause && p.isPaused {
		p.nextAt = now.Add(p.paused)
	}
	p.isPaused = pause
	p.poke()
	if pause {
		return "Rotation paused.", nil
	}
	return "Rotation continues.", nil
}

/* ---------------- connection ---------------- */

// Connected: logged in, or an interrupted connection is back. The first login
// includes the presence. After that updates may have been lost, so it's sent again.
func (p *Presence) Connected(login bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.connected, p.sent, p.tryAt = true, nil, time.Time{}
	if login {
		p.sent, p.login = p.login, nil
		// events can overtake each other: the servers may have just been loaded
		if ago := now.Sub(p.guildsAt); ago < 0 || ago > guildsTimeout {
			p.guildsAt = now.Add(guildsTimeout)
		}
	}
	p.poke()
}

func (p *Presence) GuildsLoaded() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.guildsAt = time.Now()
	p.poke()
}

// Initial is the presence to log in with. It must always be given: the library
// only remembers the presence for reconnecting if there was one from the start.
func (p *Presence) Initial() gateway.ConfigOpt {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, _ := p.currentLocked()
	if countsServers(a) || presence.Uses(a.Text, "ping") {
		a = presence.Activity{Type: presence.None} // not known yet
	}
	a.Text = presence.Resolve(a.Text, p.values())
	p.login = &shownPresence{p.cfg.Status, a}
	return gateway.WithPresenceOpts(presenceOpts(*p.login)...)
}

func countsServers(a presence.Activity) bool {
	return presence.Uses(a.Text, "servers", "members", "channels")
}

/* ---------------- sending ---------------- */

func (p *Presence) currentLocked() (presence.Activity, string) {
	for _, x := range p.cfg.Presets {
		if x.ID == p.preset {
			return x.Activity, x.Name
		}
	}
	return p.cfg.Activity, ""
}

func presenceOpts(s shownPresence) []gateway.PresenceOpt {
	opts := []gateway.PresenceOpt{gateway.WithOnlineStatus(discord.OnlineStatus(s.Status))}
	switch s.Type {
	case presence.Playing:
		return append(opts, gateway.WithPlayingActivity(s.Text))
	case presence.Streaming:
		return append(opts, gateway.WithStreamingActivity(s.Text, s.URL))
	case presence.Listening:
		return append(opts, gateway.WithListeningActivity(s.Text))
	case presence.Watching:
		return append(opts, gateway.WithWatchingActivity(s.Text))
	case presence.Competing:
		return append(opts, gateway.WithCompetingActivity(s.Text))
	case presence.Custom:
		return append(opts, gateway.WithCustomActivity(s.Text))
	}
	// Discord wants an empty list here, not null
	return append(opts, func(m *gateway.MessageDataPresenceUpdate) { m.Activities = []discord.Activity{} })
}

// step does what's due now. It returns the presence to send, if any, and how
// long to wait for the next step.
func (p *Presence) step() (*shownPresence, time.Duration) {
	values := p.values() // looks at the music players, so not while holding the lock
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	wait := time.Hour
	until := func(t time.Time) { wait = min(wait, max(t.Sub(now), time.Millisecond)) }

	if p.rotatingLocked() && !p.isPaused && p.connected {
		if !now.Before(p.nextAt) {
			p.advanceLocked(now)
		}
		until(p.nextAt)
	}
	p.waiting = false
	if !p.connected {
		return nil, wait
	}
	if now.Before(p.tryAt) {
		until(p.tryAt)
		return nil, wait
	}
	a, _ := p.currentLocked()
	template := a.Text
	if countsServers(a) && now.Before(p.guildsAt) {
		until(p.guildsAt) // the numbers would be too low
		return nil, wait
	}
	a.Text = presence.Resolve(a.Text, values)
	want := shownPresence{p.cfg.Status, a}
	live := a.Text != template // has variables
	if live {
		until(now.Add(refreshEvery))
	}
	if p.sent != nil && *p.sent == want {
		return nil, wait
	}
	p.sentAt = slices.DeleteFunc(p.sentAt, func(t time.Time) bool { return now.Sub(t) >= presenceWindow })
	if len(p.sentAt) >= presenceBurst {
		p.waiting = true
		until(p.sentAt[0].Add(presenceWindow))
		return nil, wait
	}
	p.sentAt = append(p.sentAt, now)
	return &want, wait
}

// Run keeps the presence up to date until ctx ends.
func (p *Presence) Run(ctx context.Context) {
	for {
		want, wait := p.step()
		if want != nil {
			sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := p.send(sendCtx, presenceOpts(*want)...)
			cancel()
			p.mu.Lock()
			if err == nil {
				p.sent, p.err = want, ""
			} else if ctx.Err() == nil {
				if p.err == "" {
					log.Printf("Presence: couldn't update it, trying again: %v", err)
				}
				p.err, p.tryAt = err.Error(), time.Now().Add(retryAfter)
				wait = min(wait, retryAfter)
			}
			p.mu.Unlock()
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-p.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

/* ---------------- the bot ---------------- */

// State is what the dashboard shows.
func (p *Presence) State() *api.PresenceNow {
	values := p.values()
	p.mu.Lock()
	defer p.mu.Unlock()
	s := &api.PresenceNow{Preset: p.preset, Rotates: p.rotatingLocked(), Paused: p.isPaused, Waiting: p.waiting, Error: p.err, Values: values}
	if p.sent != nil {
		s.Status, s.Active = p.sent.Status, new(p.sent.Activity.View())
	}
	_, s.Name = p.currentLocked()
	if s.Rotates {
		left := time.Until(p.nextAt)
		if p.isPaused {
			left = p.paused
		}
		s.NextIn = int(max(left+time.Second-1, 0) / time.Second)
	}
	return s
}

// fmtUptime: "3d 4h", "4h 12m", "12m"
func fmtUptime(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m >= 24*60:
		return fmt.Sprintf("%dd %dh", m/(24*60), m/60%24)
	case m >= 60:
		return fmt.Sprintf("%dh %dm", m/60, m%60)
	}
	return fmt.Sprintf("%dm", m)
}

func (p *Presence) botValues() map[string]string {
	b := p.bot
	v := map[string]string{"version": version, "commands": strconv.Itoa(len(b.Commands)), "uptime": fmtUptime(time.Since(b.Started)),
		"servers": "0", "members": "0", "channels": "0", "ping": "?"}
	voice, playing := p.counts()
	v["voice"], v["players"] = strconv.Itoa(voice), strconv.Itoa(playing)
	if b.Client == nil {
		return v
	}
	servers, members := 0, 0
	for g := range b.Client.Caches.Guilds() {
		servers++
		members += g.MemberCount
	}
	v["servers"], v["members"] = core.FmtNum(int64(servers)), core.FmtNum(int64(members))
	v["channels"] = core.FmtNum(int64(b.Client.Caches.ChannelsLen()))
	if ms := p.lastPing.Load(); ms > 0 {
		v["ping"] = strconv.FormatInt(ms, 10)
	}
	return v
}

// measurePing runs when Discord answers a heartbeat (about every 40 seconds). The
// library doesn't lock the times Latency uses. They're written a round trip before
// this and not again until the next heartbeat, so this is the moment to read them.
func (p *Presence) measurePing(e *events.HeartbeatAck) {
	if ms := e.Client().Gateway.Latency().Milliseconds(); ms >= 0 && ms < 60_000 {
		p.lastPing.Store(max(ms, 1))
	}
}

// sendPresence only touches the library while the connection is up: it changes
// the presence that's used for logging in again.
func (p *Presence) sendToDiscord(ctx context.Context, opts ...gateway.PresenceOpt) error {
	b := p.bot
	if b.Client == nil || !b.Client.HasGateway() || b.Client.Gateway.Status() != gateway.StatusReady {
		return discord.ErrShardNotReady
	}
	return b.Client.SetPresence(ctx, opts...)
}
