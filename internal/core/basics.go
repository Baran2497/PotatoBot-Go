package core

import (
	"cmp"
	"fmt"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
)

// Basics are the small things every bot has. They can't be switched off.
func (b *Bot) Basics() Feature {
	f := Feature{
		Intents: gateway.IntentGuilds | gateway.IntentGuildMembers, // members: switch it on in the Developer Portal
		Commands: []Command{
			Cmd("help", "Show all commands", b.help),
			Cmd("ping", "Check that the bot is working and how fast it answers", func(c *Ctx) {
				took := time.Since(c.Event.ID().Time())
				c.OK(fmt.Sprintf("🏓 Pong! Answered in **%d ms** (connection to Discord: %d ms).", took.Milliseconds(), b.Client.Gateway.Latency().Milliseconds()))
			}),
			OwnerCmd("staff", "Choose who can moderate this server, and where that's logged", b.staff,
				Sub("add", "Let a role moderate", OptRole("role", "Everyone with this role becomes a moderator")),
				Sub("remove", "Take that right away again", OptRole("role", "Which role")),
				Sub("log", "Choose the log channel, or switch the log off", OptChannel("channel", "Where to log (leave this out to switch the log off)")),
				Sub("show", "Show the moderator roles and the log channel"),
			),
		},
		Help: map[string][]string{
			HelpEveryone: {
				"`/ping` — check the bot is working",
			},
			HelpOwner: {
				"`/staff add` `remove` `log` `show` — who can moderate, and where that's logged",
			},
		},
		Events: []bot.EventListener{bot.NewListenerFunc(welcome)},
	}
	if fact := b.Cfg.Brand.Fact; fact != "" {
		about := Truncate(cmp.Or(b.Cfg.Brand.Emoji, b.Cfg.Brand.Name), 100) // Discord refuses all commands if one has no description
		f.Commands = append(f.Commands, Cmd("facts", about, func(c *Ctx) { c.Send(Reply{Content: Truncate(fact, 2000)}) }))
	}
	return f
}

// welcome greets new members in a channel named "member-log", if there is one.
func welcome(e *events.GuildMemberJoin) {
	for ch := range e.Client().Caches.ChannelsForGuild(e.GuildID) {
		if ch.Name() == "member-log" && ch.Type() == discord.ChannelTypeGuildText {
			_, _ = e.Client().Rest.CreateMessage(ch.ID(), discord.NewMessageCreate().
				WithContentf("Welcome to the server, <@%d>", e.Member.User.ID))
			return
		}
	}
}
