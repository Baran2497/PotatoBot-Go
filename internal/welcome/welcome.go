// Package welcome greets new members and gives them a role. Both are chosen on the
// dashboard, and neither needs the other.
package welcome

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

type Welcome struct{ *core.Bot }

func New(b *core.Bot) *Welcome { return &Welcome{b} }

func (b *Welcome) Feature() core.Feature {
	return core.Feature{
		Name:    "welcome",
		Intents: gateway.IntentGuilds | gateway.IntentGuildMembers,
		Events: []bot.EventListener{
			bot.NewListenerFunc(b.greet),
			bot.NewListenerFunc(func(e *events.GuildMemberJoin) {
				if !e.Member.Pending {
					b.giveRole(e.Member)
				}
			}),
			bot.NewListenerFunc(func(e *events.GuildMemberUpdate) {
				if e.OldMember.Pending && !e.Member.Pending { // they accepted the server's rules
					b.giveRole(e.Member)
				}
			}),
		},
	}
}

func (b *Welcome) greet(e *events.GuildMemberJoin) {
	g := b.DB.Settings(uint64(e.GuildID)).Greeting
	if g == nil {
		memberLog(e)
		return
	}
	if !g.On || e.Member.User.Bot {
		return
	}
	guild, _ := b.Client.Caches.Guild(e.GuildID)
	text := fill(g.Text, fmt.Sprintf("<@%d>", e.Member.User.ID), core.Clean(guild.Name, 100), core.FmtNum(int64(guild.MemberCount)))
	if _, err := b.Client.Rest.CreateMessage(g.Channel, discord.NewMessageCreate().WithContent(text).
		WithAllowedMentions(&discord.AllowedMentions{Users: []snowflake.ID{e.Member.User.ID}})); err != nil {
		log.Printf("Couldn't welcome someone in channel %d: %v", g.Channel, err)
	}
}

func fill(text, user, server, members string) string {
	return strings.NewReplacer("{user}", user, "{server}", server, "{members}", members).Replace(text)
}

// memberLog is what the bot did before there was anything to choose: it greets new
// members in a channel named "member-log", if there is one.
func memberLog(e *events.GuildMemberJoin) {
	for ch := range e.Client().Caches.ChannelsForGuild(e.GuildID) {
		if ch.Name() == "member-log" && ch.Type() == discord.ChannelTypeGuildText {
			_, _ = e.Client().Rest.CreateMessage(ch.ID(), discord.NewMessageCreate().
				WithContentf("Welcome to the server, <@%d>", e.Member.User.ID))
			return
		}
	}
}

func (b *Welcome) giveRole(m discord.Member) {
	if role := b.DB.Settings(uint64(m.GuildID)).NewRole; role != 0 && !m.User.Bot {
		_ = b.GiveRole(m.GuildID, m.User.ID, role, "New member") // it logs what goes wrong
	}
}

/* ---------------- choosing, on the dashboard ---------------- */

// SetGreeting changes the welcome message. Only for the bot's owner: the dashboard
// checks that.
func (b *Welcome) SetGreeting(guild snowflake.ID, by core.Actor, g storage.Greeting) (string, error) {
	g.Text = strings.TrimSpace(g.Text)
	// with the longest names Discord allows, so it always fits
	if longest := fill(g.Text, "<@"+strings.Repeat("0", 20)+">", strings.Repeat("x", 200), "1,000,000,000"); len([]rune(longest)) > 2000 {
		return "", errors.New("That message is too long for Discord. Make it shorter.")
	}
	text, entry := "New members aren't greeted.", core.LogEntry{What: "👋 Welcome message switched off", By: by}
	if g.On {
		if g.Text == "" {
			return "", errors.New("Write a message first.")
		}
		if err := b.CanPost(guild, g.Channel); err != nil {
			return "", err
		}
		text = fmt.Sprintf("New members are greeted in <#%d> now.", g.Channel)
		entry.What, entry.Channel, entry.Message = "👋 Welcome message changed", g.Channel, g.Text
	}
	b.DB.UpdateSettings(uint64(guild), func(s *storage.GuildSettings) { s.Greeting = &g })
	b.LogAction(guild, entry)
	return text, nil
}

// SetNewRole changes which role new members get, 0 = none.
func (b *Welcome) SetNewRole(guild snowflake.ID, by core.Actor, role snowflake.ID) (string, error) {
	text, what := "New members don't get a role.", "👋 No role for new members anymore"
	if role != 0 {
		if err := b.ChooseRole(guild, role); err != nil {
			return "", err
		}
		r, _ := b.Client.Caches.Role(guild, role)
		name := core.Clean(cmp.Or(r.Name, "that role"), 100)
		text, what = fmt.Sprintf("New members get **%s** now.", name), "👋 New members get the role "+name
	}
	b.DB.UpdateSettings(uint64(guild), func(s *storage.GuildSettings) { s.NewRole = role })
	b.LogAction(guild, core.LogEntry{What: what, By: by})
	return text, nil
}

// WelcomeProblems is why new members aren't greeted or don't get their role.
func (b *Welcome) WelcomeProblems(guild snowflake.ID) []string {
	out := []string{}
	s := b.DB.Settings(uint64(guild))
	if s.Greeting != nil && s.Greeting.On {
		if err := b.CanPost(guild, s.Greeting.Channel); err != nil {
			out = append(out, err.Error())
		}
	}
	if s.NewRole != 0 {
		if why := b.RoleProblem(guild, s.NewRole); why != "" {
			out = append(out, why)
		}
	}
	return out
}
