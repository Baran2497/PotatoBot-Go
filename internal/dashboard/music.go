package dashboard

// The music page, and /panel, which gives people their link to it.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/api"
	"potatobot/internal/core"
)

func (b *Dashboard) Feature() core.Feature {
	return core.Feature{
		Name:     "dashboard",
		Commands: []core.Command{core.Cmd("panel", "Get your link to the dashboard", b.panel)},
		Help: map[string][]string{
			"Music 🎶": {
				"`/panel` — your link to the dashboard: search, play and queue songs in your browser",
			},
		},
	}
}

func (b *Dashboard) panel(c *core.Ctx) {
	b.mu.Lock()
	site := b.site
	b.mu.Unlock()
	switch {
	case site == "":
		c.Fail("The dashboard isn't running. Start the bot with `start.command` or `start.bat`.")
		return
	case !b.Cfg.On("music") && !b.IsOwner(c.User.ID):
		c.Fail("The dashboard is for music, and that's switched off.")
		return
	}
	code := rand.Text()
	b.send(api.Answer{Login: &api.Login{Code: code, User: c.User.ID.String(), Name: b.userName(c.Guild, c.User.ID), Guild: c.Guild.String()}})
	extra := ""
	if strings.Contains(site, "://localhost") {
		extra = "\n\n*The dashboard only works on the computer running the bot right now. To use it from anywhere, install `cloudflared` (see docs/install.md).*"
	}
	// the link logs you in, so only you can see it
	c.Send(core.Reply{Embeds: []discord.Embed{b.Embed(fmt.Sprintf("🎛️ **[Open the dashboard](%s/#login=%s)**\n\nSearch for songs, paste links and control the queue from your browser.\n"+
		"This link is just for you and works once, within 10 minutes. Don't share it.%s", site, code, extra)).WithTitle("Dashboard")}, Ephemeral: true})
}

func (b *Dashboard) userName(guild, user snowflake.ID) string {
	if m, ok := b.Client.Caches.Member(guild, user); ok {
		return core.MemberName(m)
	}
	return "the owner"
}

func isVoice(ch discord.GuildChannel) bool {
	return ch.Type() == discord.ChannelTypeGuildVoice || ch.Type() == discord.ChannelTypeGuildStageVoice
}

func (b *Dashboard) controlMusic(g, user snowflake.ID, e api.Envelope) api.Player {
	p := b.Overview(g)
	if ch, ok := b.Client.Caches.Channel(b.BotChannel(g)); ok && !b.may(e, ch, discord.PermissionViewChannel) {
		p.Channel = hiddenChannel
	}
	p.Yours = b.UserVoiceChannel(g, user) != 0
	listeners := map[snowflake.ID]int{}
	for vs := range b.Client.Caches.VoiceStates(g) {
		if vs.ChannelID != nil {
			listeners[*vs.ChannelID]++
		}
	}
	var found []discord.GuildChannel
	for ch := range b.Client.Caches.ChannelsForGuild(g) {
		if isVoice(ch) && b.may(e, ch, join) {
			found = append(found, ch)
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Position() < found[j].Position() })
	p.Channels = []api.Voice{}
	for _, ch := range found[:min(len(found), 100)] {
		p.Channels = append(p.Channels, api.Voice{ID: ch.ID().String(), Name: ch.Name(), Listeners: listeners[ch.ID()]})
	}
	return p
}

func (b *Dashboard) controlSearch(g snowflake.ID, user, text string) (any, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 200 {
		return []api.Song{}, nil
	}
	// the page searches while someone types: only their newest search matters
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b.mu.Lock()
	if stop := b.searches[user]; stop != nil {
		stop()
	}
	b.searches[user] = cancel
	b.mu.Unlock()
	found, err := b.Search(ctx, text, 6)
	b.mu.Lock()
	if ctx.Err() == nil {
		delete(b.searches, user)
	}
	b.mu.Unlock()
	if errors.Is(ctx.Err(), context.Canceled) {
		return []api.Song{}, nil // the page has moved on
	}
	if err != nil {
		return nil, err
	}
	out := []api.Song{}
	for _, t := range found {
		v := t.View()
		v.Blocked = b.Blacklist(g).Blocks(t)
		out = append(out, v)
	}
	return out, nil
}

func (b *Dashboard) controlPlay(g, user snowflake.ID, e api.Envelope) (string, error) {
	r := e.Request
	if strings.TrimSpace(r.Text) == "" || len(r.Text) > 500 {
		return "", errors.New("enter a song or a link first")
	}
	var ch snowflake.ID
	if r.Channel != "" {
		ch = core.ParseID(r.Channel)
		if c, ok := b.Client.Caches.Channel(ch); !ok || c.GuildID() != g || !isVoice(c) || !b.may(e, c, join) {
			return "", errors.New("that voice channel doesn't exist")
		}
	}
	return b.Play(g, user, b.userName(g, user)+" (web)", 0, ch, r.Text)
}

func (b *Dashboard) controlPlayer(g snowflake.ID, r api.Request) (string, error) {
	switch r.Action {
	case "skip":
		return b.Skip(g)
	case "pause":
		return b.Pause(g)
	case "resume":
		return b.Resume(g)
	case "stop":
		return b.Stop(g)
	case "leave":
		return b.Leave(g)
	case "shuffle":
		return b.Shuffle(g)
	case "volume":
		return b.SetVolume(g, r.Amount)
	case "remove":
		return b.Remove(g, r.Amount)
	}
	return "", errors.New("unknown action")
}
