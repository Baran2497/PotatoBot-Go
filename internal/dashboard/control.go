// Package dashboard is the bot's side of the dashboard.
//
// The website itself is served by launcher/, which starts the bot and talks to
// it through its input and output: one api.Envelope per line in, one api.Answer
// per line out. The bot has no web server, so nothing else can reach this.
package dashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/api"
	"potatobot/internal/core"
	"potatobot/internal/filter"
	"potatobot/internal/moderation"
	"potatobot/internal/music"
	"potatobot/internal/presence/live"
	"potatobot/internal/ranking"
	"potatobot/internal/rolemenu"
	"potatobot/internal/storage"
	"potatobot/internal/welcome"
)

// Dashboard is everything the dashboard can ask the bot.
type Dashboard struct {
	*core.Bot
	*filter.Filter
	*ranking.Ranking
	*moderation.Moderation
	*music.Music
	*welcome.Welcome
	*rolemenu.RoleMenu
	Presence *live.Presence

	mu       sync.Mutex
	out      io.Writer // to the launcher, nil if the bot was started without it
	site     string    // the dashboard's address, "" = not known (yet)
	searches map[string]context.CancelFunc
}

func New(b *core.Bot, filter *filter.Filter, ranking *ranking.Ranking, moderation *moderation.Moderation, music *music.Music,
	welcome *welcome.Welcome, rolemenu *rolemenu.RoleMenu) *Dashboard {
	return &Dashboard{Bot: b, Filter: filter, Ranking: ranking, Moderation: moderation, Music: music, Welcome: welcome, RoleMenu: rolemenu,
		Presence: live.New(b, music.Counts), searches: map[string]context.CancelFunc{}}
}

// ServeControl answers requests until in is closed.
func (b *Dashboard) ServeControl(in io.Reader, out io.Writer, ready func() bool) {
	b.mu.Lock()
	b.out = out
	b.mu.Unlock()
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e api.Envelope
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		answer := func() {
			a := api.Answer{ID: e.ID}
			data, err := any(nil), errors.New("the bot is still connecting")
			if ready() || e.Op == "site" {
				data, err = b.safeControl(e)
			}
			if err != nil {
				a.Error = b.plain(e, err.Error())
			} else {
				a.Data, _ = json.Marshal(data)
			}
			b.send(a)
		}
		if e.Op == "site" { // the newest address must win
			answer()
		} else {
			go answer()
		}
	}
}

func (b *Dashboard) send(a api.Answer) {
	line, _ := json.Marshal(a)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.out != nil {
		_, _ = b.out.Write(append(line, '\n'))
	}
}

func (b *Dashboard) safeControl(e api.Envelope) (data any, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("Dashboard: %s crashed: %v\n%s", e.Op, p, debug.Stack())
			err = errors.New("something went wrong, the log has the details")
		}
	}()
	data, err = b.control(e)
	if err != nil {
		return nil, err
	}
	if text, ok := data.(string); ok {
		data = api.Reply{Text: text}
	}
	if r, ok := data.(api.Reply); ok {
		r.Text = b.plain(e, r.Text)
		// what members do with the music isn't worth a line, and swear words don't belong in the log
		if api.Ops[e.Op].Access >= api.Owner && e.Op != "filter" {
			log.Printf("Dashboard: %s", r.Text)
		}
		data = r
	}
	return data, nil
}

var (
	mentionRe = regexp.MustCompile(`<(@|#)(\d+)>`)
	escapedRe = regexp.MustCompile(`\\([[:punct:]])`) // from core.Clean
	linkRe    = regexp.MustCompile(`\[([^\]]*)\]\(https?://[^)]*\)`)
)

// plain turns Discord's formatting into normal text.
func (b *Dashboard) plain(e api.Envelope, s string) string {
	s = linkRe.ReplaceAllString(s, "$1")
	s = mentionRe.ReplaceAllStringFunc(s, func(m string) string {
		p := mentionRe.FindStringSubmatch(m)
		id, _ := snowflake.Parse(p[2])
		if b.Client == nil {
			return m
		}
		if p[1] == "#" {
			if ch, ok := b.Client.Caches.Channel(id); ok && b.may(e, ch, discord.PermissionViewChannel) {
				return "#" + ch.Name()
			}
			return hiddenChannel
		} else if g, err := snowflake.Parse(e.Request.Guild); err == nil {
			if mem, ok := b.Client.Caches.Member(g, id); ok {
				return core.MemberName(mem)
			}
		}
		return p[2]
	})
	return escapedRe.ReplaceAllString(strings.NewReplacer("**", "", "`", "").Replace(s), "$1")
}

const hiddenChannel = "a private channel"

// may: does whoever asks have these permissions in a channel? Discord hides
// channels from members who can't open them, so the dashboard does too.
func (b *Dashboard) may(e api.Envelope, ch discord.GuildChannel, perms discord.Permissions) bool {
	m, ok := b.Client.Caches.Member(ch.GuildID(), core.ParseID(e.User))
	return e.Owner || ok && b.Client.Caches.MemberPermissionsInChannel(ch, m).Has(perms)
}

const join = discord.PermissionViewChannel | discord.PermissionConnect

func (b *Dashboard) control(e api.Envelope) (any, error) {
	r := e.Request
	switch e.Op { // from the launcher itself
	case "site":
		b.mu.Lock()
		b.site = r.Text
		b.mu.Unlock()
		return nil, nil
	case "presence":
		return b.controlPresence(r)
	}
	op, ok := api.Ops[e.Op]
	if !ok || !op.Bot {
		return nil, errors.New("unknown request")
	}
	if op.Access > api.Member && !e.Owner {
		return nil, errors.New("only the bot's owner can do this")
	}
	if op.Part != "" && !b.Cfg.On(op.Part) || !e.Owner && !b.Cfg.On("dashboard") {
		return nil, errors.New("this part of the bot is switched off in the settings")
	}
	user := core.ParseID(e.User)
	// checked every time, so someone who's kicked can't go on
	allowed := func(g snowflake.ID) bool {
		_, member := b.Client.Caches.Member(g, user)
		return e.Owner || user != 0 && member
	}
	if e.Op == "servers" {
		return b.controlServers(allowed), nil
	}
	g := core.ParseID(r.Guild)
	if _, ok := b.Client.Caches.Guild(g); !ok || g == 0 || !allowed(g) {
		return nil, errors.New("the bot isn't in that server, or you aren't") // the same for both: strangers don't need to know
	}
	// who the log says it was; they don't have to be in the server
	by := core.Actor{Owner: e.Owner}
	by.User.ID = user
	if m, ok := b.Client.Caches.Member(g, user); ok {
		by.Member = m
	}
	switch e.Op {
	case "music":
		return b.controlMusic(g, user, e), nil
	case "player":
		return textOr(b.controlPlayer(g, r))
	case "play":
		return textOr(b.controlPlay(g, user, e))
	case "search":
		return b.controlSearch(g, e.User, r.Text)
	case "server":
		return b.controlServer(g, e), nil
	case "members":
		return b.controlMembers(g, r.Text), nil
	case "member":
		return b.controlMember(g, core.ParseID(r.User))
	case "blacklist":
		return b.controlBlacklist(g, r)
	case "bans":
		return b.controlBans(g)
	case "mod":
		return b.controlMod(g, by, r)
	case "rank":
		return b.controlRank(g, r)
	case "serverrank":
		if r.Action == "giverandom" {
			if err := between("the most XP", r.Amount, 1, 1_000_000); err != nil {
				return nil, err
			}
		}
		if err := checkMultiplier(r.Multiplier); err != nil {
			return nil, err
		}
		return textOr(b.EditServerRanks(g, r.Action, int64(r.Amount), r.Multiplier))
	case "warnings":
		u := core.ParseID(r.User)
		if u == 0 {
			return nil, errors.New("pick a member first")
		}
		if err := b.ClearWarnings(g, by, discord.User{ID: u}); err != nil {
			return nil, err
		}
		return api.Reply{Text: fmt.Sprintf("Cleared the swear warnings of <@%d>.", u)}, nil
	case "lockdown":
		return textOr(b.controlLockdown(g, by, r.On))
	case "staff":
		if r.Action == "log" {
			r.Entry = r.Channel
		}
		return textOr(b.SetStaff(g, by, r.Action, core.ParseID(r.Entry)))
	case "reward":
		if err := between("the level", r.Level, 0, 1_000_000); err != nil {
			return nil, err
		}
		return textOr(b.SetReward(g, by, core.ParseID(r.Entry), int64(r.Level)))
	case "welcome":
		switch r.Action {
		case "message":
			return textOr(b.SetGreeting(g, by, storage.Greeting{On: r.On, Channel: core.ParseID(r.Channel), Text: r.Text}))
		case "role":
			return textOr(b.SetNewRole(g, by, core.ParseID(r.Entry)))
		}
	case "rolemenu":
		switch r.Action {
		case "save":
			var roles []snowflake.ID
			for _, id := range r.Roles {
				roles = append(roles, core.ParseID(id))
			}
			return textOr(b.SetMenu(g, by, core.ParseID(r.Channel), r.Text, roles))
		case "remove":
			return textOr(b.RemoveMenu(g, by))
		}
	case "filter":
		if r.Action != "block" && r.Action != "allow" && r.Action != "remove" {
			return nil, errors.New("unknown action")
		}
		return textOr(b.FilterWord(g, by, r.Action, core.Truncate(r.Text, 100)))
	}
	return nil, errors.New("unknown request")
}

func (b *Dashboard) controlLockdown(g snowflake.ID, by core.Actor, on bool) (string, error) {
	failed, err := b.SetLockdown(g, by, on)
	if err != nil {
		return "", err
	}
	text := "The server is now on lockdown. Only the owner and admins can type."
	if !on {
		text = "The server is no longer on lockdown."
		if len(failed) > 0 {
			text = moderation.PartlyLifted
		}
	}
	if len(failed) > 0 {
		text += " Couldn't update: " + strings.Join(failed[:min(len(failed), 20)], ", ")
	}
	return text, nil
}

func (b *Dashboard) controlPresence(r api.Request) (any, error) {
	text := ""
	var err error
	switch r.Action {
	case "state":
	case "reload":
		err = b.Presence.Reload(r.On)
	case "next":
		text, err = b.Presence.Next()
	case "pause", "resume":
		text, err = b.Presence.Pause(r.Action == "pause")
	default:
		err = errors.New("unknown action")
	}
	if err != nil {
		return nil, err
	}
	out := api.PresenceAnswer{Text: text, Now: b.Presence.State()}
	if me, ok := b.Client.Caches.SelfUser(); ok {
		out.Bot = &api.Named{ID: me.ID.String(), Name: core.GlobalOrUsername(me.User), Note: core.Tag(me.User), Icon: core.AvatarPNGURL(me.User)}
	}
	return out, nil
}
