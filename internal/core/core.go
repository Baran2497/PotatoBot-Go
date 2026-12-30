// Package core is what every feature builds on: the connection to Discord, slash
// commands, and small helpers for names, embeds and permissions.
package core

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/config"
	"potatobot/internal/storage"
)

// Bot is everything shared between events.
type Bot struct {
	Cfg    *config.Config
	DB     *storage.DB
	Client *bot.Client
	HTTP   *http.Client

	avatarMu    sync.Mutex
	avatars     map[string][]byte
	avatarOrder []string

	features []Feature
	Commands map[string]Command // by name
	Started  time.Time

	Logging sync.WaitGroup // posts to moderation logs, and roles being given, that are still going on

	roleMu    sync.Mutex
	roleFails map[snowflake.ID]roleFail // by role, see roles.go
}

func New(cfg *config.Config, db *storage.DB) *Bot {
	return &Bot{
		Cfg: cfg, DB: db,
		HTTP:    &http.Client{Timeout: 20 * time.Second},
		avatars: map[string][]byte{},
		Started: time.Now(),

		roleFails: map[snowflake.ID]roleFail{},
	}
}

// IsOwner: the bot owner (OWNER_ID in config.json) may use every command. What
// moderators may do is in staff.go.
func (b *Bot) IsOwner(id snowflake.ID) bool {
	o := b.Cfg.Owner()
	return o != 0 && uint64(id) == o
}

func (b *Bot) Embed(desc string) discord.Embed {
	e := discord.Embed{}.WithColor(b.Cfg.Color())
	if desc != "" {
		e = e.WithDescription(desc)
	}
	return e
}

func (b *Bot) ErrEmbed(err error) discord.Embed {
	icon := "❌ "
	if strings.HasPrefix(err.Error(), "🚫") {
		icon = ""
	}
	return b.Embed(icon + err.Error()).WithColor(0xff3b30)
}

/* ---------------- permissions ---------------- */

// BotPermsIn: the bot's permissions in a channel (threads use their parent), from the cache.
func (b *Bot) BotPermsIn(guild, channel snowflake.ID) (discord.Permissions, bool) {
	me, ok := b.Client.Caches.SelfMember(guild)
	if !ok {
		return 0, false
	}
	ch, ok := b.Client.Caches.Channel(channel)
	if !ok {
		if th, ok2 := b.Client.Caches.GuildThread(channel); ok2 && th.ParentID() != nil {
			ch, ok = b.Client.Caches.Channel(*th.ParentID())
		}
	}
	if !ok {
		return 0, false
	}
	return b.Client.Caches.MemberPermissionsInChannel(ch, me), true
}

// CanPost says why the bot can't write in a channel.
func (b *Bot) CanPost(guild, channel snowflake.ID) error {
	ch, ok := b.Client.Caches.Channel(channel)
	if _, chat := ch.(discord.GuildMessageChannel); !ok || !chat || ch.GuildID() != guild {
		return errors.New("That channel isn't in this server (anymore), or nobody can write in it.")
	}
	if perms, _ := b.BotPermsIn(guild, channel); !perms.Has(discord.PermissionViewChannel, discord.PermissionSendMessages) {
		return fmt.Errorf("I can't post in <#%d>. I need **View Channel** and **Send Messages** there.", channel)
	}
	return nil
}

func (b *Bot) GuildPerms(guild, user snowflake.ID) discord.Permissions {
	m, ok := b.Client.Caches.Member(guild, user)
	if !ok {
		return 0
	}
	return b.Client.Caches.MemberPermissions(m)
}

// ForgetWhoLeft forgets the members who left while the bot wasn't connected:
// Discord doesn't tell about them afterwards, and who's in a server decides who
// may use its dashboard. It tries until Discord answers.
func (b *Bot) ForgetWhoLeft(guild snowflake.ID) {
	known := map[snowflake.ID]bool{} // from before; whoever joins meanwhile isn't in it
	for m := range b.Client.Caches.Members(guild) {
		known[m.User.ID] = true
	}
	for wait := time.Second; len(known) > 0; wait = min(2*wait, 5*time.Minute) {
		var after snowflake.ID
		for {
			members, err := b.Client.Rest.GetMembers(guild, 1000, after)
			if err != nil {
				log.Printf("Couldn't check who left server %d, trying again: %v", guild, err)
				break
			}
			for _, m := range members {
				delete(known, m.User.ID)
			}
			if len(members) == 1000 {
				after = members[999].User.ID
				continue
			}
			for id := range known {
				b.Client.Caches.RemoveMember(guild, id)
			}
			return
		}
		time.Sleep(wait)
		if _, ok := b.Client.Caches.Guild(guild); !ok {
			return // the bot isn't in it anymore
		}
	}
}

/* ---------------- sending ---------------- */

func (b *Bot) SendEmbed(channel snowflake.ID, e discord.Embed) {
	if _, err := b.Client.Rest.CreateMessage(channel, discord.NewMessageCreate().WithEmbeds(e)); err != nil {
		log.Printf("send failed: %v", err)
	}
}
