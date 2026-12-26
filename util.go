package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

// Bot is everything shared between events.
type Bot struct {
	Cfg    *Config
	DB     *DB
	Client *bot.Client
	HTTP   *http.Client

	avatarMu    sync.Mutex
	avatars     map[string][]byte
	avatarOrder []string

	xpMu   sync.Mutex
	xpLast map[string]time.Time

	hookMu   sync.Mutex
	webhooks map[snowflake.ID]discord.IncomingWebhook

	playersMu sync.Mutex
	players   map[snowflake.ID]*Player

	panelMu     sync.Mutex
	panelURL    string
	panelAddr   string // where the panel listens ("" = it isn't running)
	panelSecret []byte
}

func NewBot(cfg *Config, db *DB) *Bot {
	return &Bot{
		Cfg: cfg, DB: db,
		HTTP:     &http.Client{Timeout: 20 * time.Second},
		avatars:  map[string][]byte{},
		xpLast:   map[string]time.Time{},
		webhooks: map[snowflake.ID]discord.IncomingWebhook{},
		players:  map[snowflake.ID]*Player{},
		panelURL: cfg.PanelURL,
	}
}

// IsOwner: the bot owner (OWNER_ID in config.json) is the only one allowed to run admin commands.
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
	return b.Embed("❌ " + err.Error()).WithColor(0xff3b30)
}

/* ---------------- users ---------------- */

// Tag is "name#1234" for old accounts, "name" for new ones.
func Tag(u discord.User) string {
	if u.Discriminator != "" && u.Discriminator != "0" {
		return u.Username + "#" + u.Discriminator
	}
	return u.Username
}

func GlobalOrUsername(u discord.User) string {
	if u.GlobalName != nil && *u.GlobalName != "" {
		return *u.GlobalName
	}
	return u.Username
}

func AvatarPNGURL(u discord.User) string {
	if u.Avatar != nil {
		return fmt.Sprintf("https://cdn.discordapp.com/avatars/%d/%s.png?size=256", u.ID, *u.Avatar)
	}
	return fmt.Sprintf("https://cdn.discordapp.com/embed/avatars/%d.png", (uint64(u.ID)>>22)%6)
}

func AvatarURL(u discord.User) string {
	if u.Avatar != nil {
		return fmt.Sprintf("https://cdn.discordapp.com/avatars/%d/%s.webp?size=128", u.ID, *u.Avatar)
	}
	return AvatarPNGURL(u)
}

// AvatarPNG downloads (and caches) a user's avatar, so repeat cards skip the download.
func (b *Bot) AvatarPNG(u discord.User) []byte {
	url := AvatarPNGURL(u)
	b.avatarMu.Lock()
	if data, ok := b.avatars[url]; ok {
		b.avatarMu.Unlock()
		return data
	}
	b.avatarMu.Unlock()
	resp, err := b.HTTP.Get(url)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil
	}
	b.avatarMu.Lock()
	defer b.avatarMu.Unlock()
	if len(b.avatarOrder) >= 300 {
		delete(b.avatars, b.avatarOrder[0])
		b.avatarOrder = b.avatarOrder[1:]
	}
	b.avatars[url] = data
	b.avatarOrder = append(b.avatarOrder, url)
	return data
}

// DisplayName of a message author (server nickname, then display name, then username).
func DisplayName(m discord.Message) string {
	if m.Member != nil && m.Member.Nick != nil && *m.Member.Nick != "" {
		return *m.Member.Nick
	}
	return GlobalOrUsername(m.Author)
}

func MemberName(m discord.Member) string {
	if m.Nick != nil && *m.Nick != "" {
		return *m.Nick
	}
	return GlobalOrUsername(m.User)
}

var idRe = regexp.MustCompile(`^(?:<@!?|<#)?(\d{17,20})>?$`)

func ParseID(s string) snowflake.ID {
	m := idRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	n, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return snowflake.ID(n)
}

// Truncate cuts s to at most n characters.
func Truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

/* ---------------- numbers ---------------- */

// FmtNum: 1234567 -> "1,234,567"
func FmtNum(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var out strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(c)
	}
	if neg {
		return "-" + out.String()
	}
	return out.String()
}

// FmtDuration: 185 -> "3:05", 3723 -> "1:02:03"
func FmtDuration(secs uint64) string {
	h, m, s := secs/3600, secs/60%60, secs%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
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

func (b *Bot) GuildPerms(guild, user snowflake.ID) discord.Permissions {
	m, ok := b.Client.Caches.Member(guild, user)
	if !ok {
		return 0
	}
	return b.Client.Caches.MemberPermissions(m)
}

/* ---------------- sending ---------------- */

func (b *Bot) SendEmbed(channel snowflake.ID, e discord.Embed) *discord.Message {
	msg, err := b.Client.Rest.CreateMessage(channel, discord.NewMessageCreate().WithEmbeds(e))
	if err != nil {
		log.Printf("send failed: %v", err)
		return nil
	}
	return msg
}
