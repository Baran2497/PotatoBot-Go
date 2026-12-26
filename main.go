// PotatoBot (Go) — ranking, level-up images, swear/slur filter, music with a
// web panel, and owner-only admin commands. Built on disgo (with DAVE voice
// encryption via godave/libdave, which Discord requires since March 2026).
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave/golibdave"
	"github.com/disgoorg/snowflake/v2"
)

// exitConfig: configuration problem (bad token, missing intents) — start.command / start.bat won't auto-restart.
const exitConfig = 78

func main() {
	log.SetFlags(log.Ltime)
	// run from the folder that holds config.json
	if _, err := os.Stat("config.json"); err != nil {
		if exe, err := os.Executable(); err == nil {
			_ = os.Chdir(filepath.Dir(exe))
		}
	}

	cfg, err := LoadConfig("config.json")
	if err != nil {
		log.Print(err)
		os.Exit(exitConfig)
	}
	if cfg.Token == "" {
		log.Print("No bot token. Put yours in config.json (TOKEN), or set the DISCORD_TOKEN environment variable.")
		os.Exit(exitConfig)
	}
	db, err := OpenDB("data/enmap.sqlite")
	if err != nil {
		log.Printf("Could not open the database: %v", err)
		os.Exit(1)
	}
	defer db.Close()
	globalFilter() // build the word list now, not on the first message
	b := NewBot(cfg, db)
	b.panelSecret = LoadSecret("data/panel_secret")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client, err := disgo.New(cfg.Token,
		bot.WithGatewayConfigOpts(gateway.WithIntents(
			gateway.IntentGuilds,
			gateway.IntentGuildMessages,
			gateway.IntentMessageContent, // privileged: enable in the Developer Portal
			gateway.IntentGuildMembers,   // privileged: enable in the Developer Portal
			gateway.IntentGuildVoiceStates,
		)),
		bot.WithCacheConfigOpts(cache.WithCaches(cache.FlagGuilds, cache.FlagMembers, cache.FlagChannels, cache.FlagRoles, cache.FlagVoiceStates)),
		bot.WithMemberChunkingFilter(bot.MemberChunkingFilterAll),
		bot.WithEventManagerConfigOpts(bot.WithAsyncEventsEnabled()),
		// Discord requires end-to-end encrypted voice (DAVE); this uses Discord's own libdave
		bot.WithVoiceManagerConfigOpts(voice.WithDaveSessionCreateFunc(golibdave.NewSession)),
		bot.WithEventListenerFunc(func(e *events.Ready) {
			log.Printf("Logged in as %s | slash commands | owner %s", Tag(e.User.User), string(cfg.OwnerID))
			if cfg.Owner() == 0 {
				log.Print("WARNING: OWNER_ID in config.json is not a Discord user id yet, so nobody can use the owner commands. See the readme for how to get yours.")
			}
			go b.ClearGlobalCommands() // old commands from earlier bot programs
			for _, g := range e.Guilds {
				go b.RegisterSlash(g.ID)
			}
			b.StartTunnel(ctx) // only after a successful login
		}),
		bot.WithEventListenerFunc(func(e *events.GuildJoin) { b.RegisterSlash(e.GuildID) }),
		bot.WithEventListenerFunc(func(e *events.GuildMessageCreate) {
			m := e.Message
			if m.Author.Bot || m.WebhookID != nil {
				return
			}
			if b.Censor(e.GuildID, m) { // swear / slur filter (everyone except the owner)
				return
			}
			b.HandleXP(e.GuildID, m) // XP for chatting (commands are slash commands, handled below)
		}),
		// also censor messages that get edited into swears
		bot.WithEventListenerFunc(func(e *events.GuildMessageUpdate) {
			m := e.Message
			// no edit time = Discord only added a link preview; don't warn someone twice for that
			if m.Author.Bot || m.WebhookID != nil || m.EditedTimestamp == nil {
				return
			}
			b.Censor(e.GuildID, m)
		}),
		bot.WithEventListenerFunc(func(e *events.GuildMemberJoin) {
			for ch := range e.Client().Caches.ChannelsForGuild(e.GuildID) {
				if ch.Name() == "member-log" && ch.Type() == discord.ChannelTypeGuildText {
					_, _ = e.Client().Rest.CreateMessage(ch.ID(), discord.NewMessageCreate().
						WithContentf("Welcome to the server, <@%d>", e.Member.User.ID))
					return
				}
			}
		}),
		bot.WithEventListenerFunc(func(e *events.ApplicationCommandInteractionCreate) { b.HandleSlash(e) }),
		bot.WithEventListenerFunc(func(e *events.ComponentInteractionCreate) {
			page, author, ok := parseLBButton(e.Data.CustomID())
			if !ok || e.GuildID() == nil {
				return
			}
			if e.User().ID != author {
				_ = e.CreateMessage(discord.NewMessageCreate().
					WithContent("Run `/leaderboard` yourself to browse.").WithEphemeral(true))
				return
			}
			embed, rows := b.leaderboardPage(*e.GuildID(), page, author)
			_ = e.UpdateMessage(discord.NewMessageUpdate().WithEmbeds(embed).WithComponents(rows...))
		}),
		// leave the voice channel a while after everyone else left it
		bot.WithEventListenerFunc(func(e *events.GuildVoiceStateUpdate) {
			guild, me := e.VoiceState.GuildID, e.Client().ID()
			if e.VoiceState.UserID == me {
				if e.VoiceState.ChannelID != nil {
					b.moved(guild, *e.VoiceState.ChannelID) // someone dragged the bot to another channel
				} else if b.BotChannel(guild) != 0 {
					b.disconnect(guild) // kicked / disconnected: clean up the player
				}
				return
			}
			bc := b.BotChannel(guild)
			if bc != 0 && e.OldVoiceState.ChannelID != nil && *e.OldVoiceState.ChannelID == bc &&
				(e.VoiceState.ChannelID == nil || *e.VoiceState.ChannelID != bc) {
				b.scheduleIdleCheck(guild)
			}
		}),
	)
	if err != nil {
		log.Printf("Could not start: %v", err)
		var netErr net.Error
		if errors.As(err, &netErr) {
			log.Print("Couldn't reach Discord. Check the internet connection.")
			os.Exit(1) // not a config problem: the start script tries again
		}
		log.Print("Check that TOKEN in config.json is your bot's token (Developer Portal → Bot → Reset Token).")
		os.Exit(exitConfig)
	}
	b.Client = client
	b.StartPanel()

	log.Print("🥔 Starting PotatoBot (Go)...")
	if err := client.OpenGateway(ctx); err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "4004") || strings.Contains(strings.ToLower(msg), "authentication"):
			log.Print("Login failed: the bot token is invalid. Check TOKEN in config.json.")
			os.Exit(exitConfig)
		case strings.Contains(msg, "4014") || strings.Contains(msg, "4013"):
			log.Print("Login failed: turn on Message Content Intent and Server Members Intent in the Discord Developer Portal.")
			os.Exit(exitConfig)
		}
		log.Printf("Client error: %v", err)
		os.Exit(1)
	}

	<-ctx.Done()
	log.Print("Shutting down...")
	b.playersMu.Lock()
	var guilds []snowflake.ID
	for g := range b.players {
		guilds = append(guilds, g)
	}
	b.playersMu.Unlock()
	for _, g := range guilds {
		b.disconnect(g)
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client.Close(closeCtx)
}
