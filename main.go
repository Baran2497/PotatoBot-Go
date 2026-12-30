// PotatoBot (Go) — ranking, level-up images, swear/slur filter, music,
// moderation, owner-only admin commands and a dashboard. Built on disgo (with DAVE voice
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
	"sync/atomic"
	"syscall"
	"time"

	"github.com/disgoorg/disgo"
	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave/golibdave"

	"potatobot/internal/config"
	"potatobot/internal/core"
	"potatobot/internal/storage"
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

	cfg, err := config.Load("config.json")
	if err != nil {
		log.Print(err)
		os.Exit(exitConfig)
	}
	if cfg.Token == "" {
		log.Print("No bot token. Put yours in config.json (TOKEN), or set the DISCORD_TOKEN environment variable.")
		os.Exit(exitConfig)
	}
	db, err := storage.Open("data/enmap.sqlite")
	if err != nil {
		log.Printf("Could not open the database: %v", err)
		os.Exit(1)
	}
	defer db.Close()
	b := core.New(cfg, db)
	dashboard, features := newFeatures(b)
	b.Use(features...)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var connecting atomic.Bool
	connecting.Store(true)
	if os.Getenv("POTATOBOT_GUI") != "" { // started by launcher/: it closes our input to stop us
		go func() {
			dashboard.ServeControl(os.Stdin, os.Stdout, func() bool { return !connecting.Load() }) // until it's closed
			if connecting.Load() {
				os.Exit(0) // nothing to clean up yet, don't wait for Discord to answer
			}
			stop()
		}()
	}

	client, err := disgo.New(cfg.Token,
		bot.WithGatewayConfigOpts(gateway.WithIntents(b.Intents()), dashboard.Presence.Initial()),
		bot.WithCacheConfigOpts(cache.WithCaches(cache.FlagGuilds, cache.FlagMembers, cache.FlagChannels, cache.FlagRoles, cache.FlagVoiceStates)),
		bot.WithMemberChunkingFilter(bot.MemberChunkingFilterAll),
		bot.WithEventManagerConfigOpts(bot.WithAsyncEventsEnabled()),
		// Discord requires end-to-end encrypted voice (DAVE); this uses Discord's own libdave
		bot.WithVoiceManagerConfigOpts(voice.WithDaveSessionCreateFunc(golibdave.NewSession)),
		bot.WithEventListenerFunc(func(e *events.Ready) {
			log.Printf("Logged in as %s | slash commands | owner %s", core.Tag(e.User.User), string(cfg.OwnerID))
			if cfg.Owner() == 0 {
				log.Print("WARNING: OWNER_ID in config.json is not a Discord user id yet, so nobody can use the owner commands. docs/install.md says how to get yours.")
			}
			go b.ClearGlobalCommands() // old commands from earlier bot programs
			for _, g := range e.Guilds {
				go b.RegisterSlash(g.ID)
				go b.ForgetWhoLeft(g.ID)
			}
		}),
		bot.WithEventListenerFunc(func(e *events.GuildJoin) { b.RegisterSlash(e.GuildID) }),
		bot.WithEventListenerFunc(func(e *events.GuildMessageCreate) { b.HandleMessage(e.GuildID, e.Message, false) }),
		bot.WithEventListenerFunc(func(e *events.GuildMessageUpdate) {
			// no edit time = Discord only added a link preview; don't warn someone twice for that
			if e.Message.EditedTimestamp != nil {
				b.HandleMessage(e.GuildID, e.Message, true)
			}
		}),
		bot.WithEventListenerFunc(b.HandleSlash),
		bot.WithEventListeners(b.Listeners()...),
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
	connecting.Store(false)
	go dashboard.Presence.Run(ctx)
	go db.KeepBackups(ctx, "data/backups")

	log.Printf("%s Starting %s...", cfg.Brand.Emoji, cfg.Brand.Name)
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
	b.Close()
	closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client.Close(closeCtx)
}
