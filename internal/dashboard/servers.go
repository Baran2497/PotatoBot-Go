package dashboard

// Members, ranks, moderation and lists: only for the owner.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/api"
	"potatobot/internal/core"
	"potatobot/internal/moderation"
	"potatobot/internal/music"
	"potatobot/internal/ranking"
	"potatobot/internal/storage"
)

const (
	maxMembersShown = 50
	maxLevelEdit    = 1_000_000_000_000
)

func between(what string, n, lo, hi int) error {
	if n < lo || n > hi {
		return fmt.Errorf("%s must be between %s and %s", what, core.FmtNum(int64(lo)), core.FmtNum(int64(hi)))
	}
	return nil
}

func textOr(s string, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return s, nil
}

func checkMultiplier(m float64) error {
	if !(m >= 0 && m <= 100) {
		return errors.New("the XP speed must be between 0 and 100")
	}
	return nil
}

func (b *Dashboard) controlMod(g snowflake.ID, by core.Actor, r api.Request) (any, error) {
	m := moderation.ModRequest{By: by, Action: r.Action, User: core.ParseID(r.User), Reason: r.Reason, Message: strings.TrimSpace(r.Text),
		Minutes: r.Amount, Amount: r.Amount, Seconds: r.Amount}
	var err error
	switch r.Action {
	case "kick", "ban", "unban", "timeout", "untimeout":
		if m.User == 0 {
			err = errors.New("pick a member first")
		} else if r.Action == "timeout" {
			err = between("the minutes", r.Amount, 1, 40320)
		}
	default:
		m.Channel = core.ParseID(r.Channel)
		if ch, ok := b.Client.Caches.Channel(m.Channel); !ok || ch.GuildID() != g {
			return nil, errors.New("pick a channel first")
		}
		switch r.Action {
		case "purge":
			err = between("the number of messages", r.Amount, 1, 100)
		case "slowmode":
			err = between("the seconds", r.Amount, 0, 21600)
		case "say":
			err = between("the message length", len([]rune(m.Message)), 1, 2000)
		}
	}
	if err != nil {
		return nil, err
	}
	return textOr(b.Mod(g, m))
}

func (b *Dashboard) controlRank(g snowflake.ID, r api.Request) (any, error) {
	m, ok := b.Client.Caches.Member(g, core.ParseID(r.User))
	if !ok {
		return nil, errors.New("that user isn't in this server")
	}
	var err error
	switch r.Action {
	case "change":
		if err = between("the level", r.Level, 1, maxLevelEdit); err == nil {
			err = between("the XP at level "+core.FmtNum(int64(r.Level)), r.XP, 0, int(min(storage.Needed(int64(r.Level))-1, ranking.MaxPointsEdit)))
		}
	case "setlevel":
		err = between("the level", r.Level, 1, maxLevelEdit)
	case "addlevels", "removelevels":
		err = between("the amount", r.Amount, 1, maxLevelEdit)
	case "addxp", "removexp":
		err = between("the amount", r.Amount, 1, ranking.MaxPointsEdit)
	case "setxp":
		err = between("the XP", r.Amount, 0, ranking.MaxPointsEdit)
	case "xpmultiplier":
		err = checkMultiplier(r.Multiplier)
	}
	if err != nil {
		return nil, err
	}
	res, err := b.EditRank(g, m.User, ranking.RankRequest{Action: r.Action, Amount: r.Amount, Level: r.Level, XP: r.XP, Multiplier: r.Multiplier, KeepXP: r.KeepXP})
	if err != nil {
		return nil, err
	}
	before, after := statsOf(&res.Old, 0), statsOf(res.Entry, b.DB.RankPosition(uint64(g), uint64(m.User.ID)))
	show := func(s api.Rank) string {
		if r.Action == "xpmultiplier" {
			return fmt.Sprintf("XP multiplier %gx", s.Multiplier)
		}
		return fmt.Sprintf("level %s with %s XP", core.FmtNum(s.Level), core.FmtNum(s.XP))
	}
	text := ""
	if from, to := show(before), show(after); from != to {
		text = fmt.Sprintf("%s: %s → %s", core.Tag(m.User), from, to)
	} else {
		text = fmt.Sprintf("%s: nothing changed, still %s", core.Tag(m.User), to)
	}
	return api.Reply{Text: text, After: &after}, nil
}

func statsOf(e *storage.Entry, position int) api.Rank {
	return api.Rank{Level: e.Level, XP: e.Points, Needed: e.NeededPoints, Multiplier: e.XPCounter, Position: position}
}

// controlServers lists the servers someone may manage.
func (b *Dashboard) controlServers(allowed func(snowflake.ID) bool) []api.Named {
	out := []api.Named{}
	for g := range b.Client.Caches.Guilds() {
		if !allowed(g.ID) {
			continue
		}
		e := api.Named{ID: g.ID.String(), Name: g.Name}
		if icon := g.IconURL(); icon != nil {
			e.Icon = *icon
		}
		if b.Cfg.On("music") {
			if p := b.Overview(g.ID); p.Current != nil {
				e.Note = p.Current.Title
				if p.Paused {
					e.Note = "Paused: " + e.Note
				}
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func (b *Dashboard) controlServer(g snowflake.ID, e api.Envelope) any {
	s := b.DB.Settings(uint64(g))
	type channel struct {
		api.Named
		pos int
	}
	var chans []channel
	for ch := range b.Client.Caches.ChannelsForGuild(g) {
		kind := ""
		switch ch.Type() {
		case discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews:
		case discord.ChannelTypeGuildVoice:
			kind = "voice"
		default:
			continue
		}
		chans = append(chans, channel{api.Named{ID: ch.ID().String(), Name: ch.Name(), Note: kind}, ch.Position()})
	}
	sort.Slice(chans, func(i, j int) bool {
		if (chans[i].Note == "") != (chans[j].Note == "") {
			return chans[i].Note == "" // text channels first
		}
		return chans[i].pos < chans[j].pos
	})
	list := []api.Named{}
	for _, c := range chans {
		list = append(list, c.Named)
	}
	// highest first, like in Discord's settings; and the chosen ones that were deleted, to take them off
	roles := []api.Role{}
	known := slices.SortedFunc(b.Client.Caches.Roles(g), func(a, z discord.Role) int { return cmp.Compare(z.Position, a.Position) })
	for _, role := range known {
		if role.ID != g && !role.Managed && role.Tags == nil {
			refused := ""
			if err := b.CanGive(g, role.ID); err != nil {
				refused = b.plain(e, err.Error())
			}
			roles = append(roles, api.Role{ID: role.ID.String(), Name: role.Name, Mods: slices.Contains(s.ModRoles, role.ID), Refused: refused})
		}
	}
	for _, id := range s.ModRoles {
		if !slices.ContainsFunc(known, func(r discord.Role) bool { return r.ID == id }) {
			roles = append(roles, api.Role{ID: id.String(), Name: "a deleted role", Mods: true})
		}
	}
	guild, _ := b.Client.Caches.Guild(g)
	out := api.Server{Channels: list, Roles: roles, Log: idOr(s.LogChannel), Warnings: b.StaffWarnings(g), Lockdown: s.Lockdown != nil, Multiplier: s.GlobalXPMultiplier,
		Block: append([]string{}, s.FilterBlock...), Allow: append([]string{}, s.FilterAllow...),
		Members: guild.MemberCount, Rewards: []api.Reward{}, NewRole: idOr(s.NewRole),
		WelcomeProblems: b.WelcomeProblems(g), MenuProblems: b.MenuProblems(g)}
	for _, r := range s.Rewards {
		out.Rewards = append(out.Rewards, api.Reward{Role: r.Role.String(), Level: r.Level, Problem: b.plain(e, b.RoleProblem(g, r.Role))})
	}
	for _, list := range [][]string{out.WelcomeProblems, out.MenuProblems} {
		for i := range list {
			list[i] = b.plain(e, list[i])
		}
	}
	if m := s.Greeting; m != nil {
		out.Greeting = &api.Greeting{On: m.On, Channel: idOr(m.Channel), Text: m.Text}
	}
	if m := s.RoleMenu; m != nil {
		out.RoleMenu = &api.RoleMenu{Channel: m.Channel.String(), Text: m.Text}
		for _, id := range m.Roles {
			out.RoleMenu.Roles = append(out.RoleMenu.Roles, id.String())
		}
	}
	return out
}

// idOr is an id for the website, "" = none.
func idOr(id snowflake.ID) string {
	if id == 0 {
		return ""
	}
	return id.String()
}

// memberInfo leaves out the leaderboard position, which takes longer to work out.
func (b *Dashboard) memberInfo(g snowflake.ID, m discord.Member) api.Person {
	e := b.DB.Entry(uint64(g), uint64(m.User.ID))
	c := api.Person{ID: m.User.ID.String(), Name: core.MemberName(m), Tag: core.Tag(m.User), Bot: m.User.Bot, Owner: b.IsOwner(m.User.ID),
		Avatar: avatar(m.User), Rank: statsOf(e, 0), Warnings: b.DB.Warnings(uint64(g), uint64(m.User.ID))}
	if t := m.CommunicationDisabledUntil; t != nil && t.After(time.Now()) {
		c.Timeout = t
	}
	return c
}

func (b *Dashboard) controlMember(g, user snowflake.ID) (any, error) {
	m, ok := b.Client.Caches.Member(g, user)
	if !ok {
		return nil, errors.New("that user isn't in this server")
	}
	c := b.memberInfo(g, m)
	c.Rank.Position = b.DB.RankPosition(uint64(g), uint64(user))
	return c, nil
}

// controlMembers finds members by name or id, highest level first.
func (b *Dashboard) controlMembers(g snowflake.ID, query string) any {
	q := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(query), "@"))
	found := []api.Person{}
	for m := range b.Client.Caches.Members(g) {
		name, tag := core.MemberName(m), core.Tag(m.User)
		if q != "" && m.User.ID.String() != q && !strings.Contains(strings.ToLower(name+"\n"+tag+"\n"+core.GlobalOrUsername(m.User)), q) {
			continue
		}
		found = append(found, b.memberInfo(g, m))
	}
	sort.Slice(found, func(i, j int) bool {
		a, z := found[i], found[j]
		switch {
		case a.Bot != z.Bot:
			return !a.Bot
		case a.Rank.Level != z.Rank.Level:
			return a.Rank.Level > z.Rank.Level
		case a.Rank.XP != z.Rank.XP:
			return a.Rank.XP > z.Rank.XP
		}
		return strings.ToLower(a.Name) < strings.ToLower(z.Name)
	})
	total := len(found)
	return api.Members{Total: total, Members: found[:min(total, maxMembersShown)]}
}

func (b *Dashboard) controlBans(g snowflake.ID) (any, error) {
	bans, err := b.Client.Rest.GetBans(g, 0, 0, 1000)
	if err != nil {
		return nil, errors.New("I can't see the bans here (I need the Ban Members permission)")
	}
	out := []api.Named{}
	for _, x := range bans {
		e := api.Named{ID: x.User.ID.String(), Name: core.Tag(x.User), Icon: avatar(x.User)}
		if x.Reason != nil {
			e.Note = *x.Reason
		}
		out = append(out, e)
	}
	return out, nil
}

// avatar is a small picture for lists.
func avatar(u discord.User) string { return u.EffectiveAvatarURL(discord.WithSize(64)) }

func (b *Dashboard) controlBlacklist(g snowflake.ID, r api.Request) (any, error) {
	switch r.Action {
	case "list":
		out := []api.Blocked{}
		for _, e := range b.BlacklistEntries(g) {
			out = append(out, api.Blocked{ID: e.ID, Match: e.Match, Title: e.Title, Artist: e.Artist, Platform: e.Platform, URL: e.URL, Reason: e.Reason, Added: e.Added})
		}
		return out, nil
	case "add":
		return textOr(b.BlacklistSong(g, music.BlacklistRequest{Match: r.Match, Link: r.Link, Title: r.Title, Artist: r.Artist, MatchURL: r.MatchURL, Reason: r.Reason}))
	case "remove":
		return textOr(b.RemoveFromBlacklist(g, r.Entry))
	}
	return nil, errors.New("unknown action")
}
