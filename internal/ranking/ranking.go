// Package ranking gives people XP and levels for chatting, with cards and a leaderboard.
package ranking

// XP for chatting, level-up images, rank cards, leaderboard, owner rank editing.

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

const MaxPointsEdit = 1_000_000_000

// Ranking gives people XP for chatting.
type Ranking struct {
	*core.Bot
	xpMu   sync.Mutex
	xpLast map[string]time.Time
}

func New(b *core.Bot) *Ranking { return &Ranking{Bot: b, xpLast: map[string]time.Time{}} }

func (b *Ranking) Feature() core.Feature {
	who := core.OptUser("user", "Who", true)
	return core.Feature{
		Name:    "ranking",
		Intents: gateway.IntentGuildMessages | gateway.IntentMessageContent, // content: switch it on in the Developer Portal
		Commands: []core.Command{
			core.Cmd("level", "Show your level, XP and progress (or someone else's)", b.rankView, core.OptUser("user", "Whose level to show", false)),
			core.Cmd("leaderboard", "Show the server leaderboard", func(c *core.Ctx) {
				embed, rows := b.leaderboardPage(c.Guild, 0, c.User.ID)
				c.Send(core.Reply{Embeds: []discord.Embed{embed}, Rows: rows})
			}),
			// "view" is for everyone, the rest is owner only
			core.Cmd("rank", "View or change ranks", b.rank,
				core.Sub("view", "Show someone's rank card", core.OptUser("user", "Whose rank to show", false)),
				core.Sub("change", "Set someone's level"+core.OwnerTag, who, core.OptInt("level", "Their new level", true, 1, 0),
					core.OptInt("xp", "XP into that level (default 0)", false, 0, 0)),
				core.Sub("addlevels", "Add levels to someone"+core.OwnerTag, who, core.OptInt("amount", "How many levels", true, 1, 0)),
				core.Sub("removelevels", "Remove levels from someone"+core.OwnerTag, who, core.OptInt("amount", "How many levels", true, 1, 0)),
				core.Sub("addxp", "Give someone XP"+core.OwnerTag, who, core.OptInt("amount", "How much XP", true, 1, MaxPointsEdit)),
				core.Sub("removexp", "Take XP from someone"+core.OwnerTag, who, core.OptInt("amount", "How much XP", true, 1, 0)),
				core.Sub("setxp", "Set someone's XP (levels them up if it's more than the level needs)"+core.OwnerTag, who,
					core.OptInt("amount", "Their XP", true, 0, MaxPointsEdit)),
				core.Sub("xpmultiplier", "How fast someone earns XP (1 = normal, 2 = double, 0 = none)"+core.OwnerTag, who,
					discord.ApplicationCommandOptionFloat{Name: "multiplier", Description: "0 to 100", Required: true, MinValue: new(0.0), MaxValue: new(100.0)}),
				core.Sub("serverxp", "How fast everyone in this server earns XP"+core.OwnerTag,
					discord.ApplicationCommandOptionFloat{Name: "multiplier", Description: "0 to 100 (1 = normal)", Required: true, MinValue: new(0.0), MaxValue: new(100.0)}),
				core.Sub("reset", "Reset someone's rank"+core.OwnerTag, who),
				core.Sub("resetall", "Reset EVERYONE's rank in this server"+core.OwnerTag,
					discord.ApplicationCommandOptionBool{Name: "confirm", Description: "Set to True to really reset everyone", Required: true}),
				core.Sub("registerall", "Add every member to the ranking"+core.OwnerTag),
				core.Sub("giverandom", "Give everyone a random amount of XP"+core.OwnerTag, core.OptInt("max", "Most XP one person can get (default 5)", false, 1, 1_000_000)),
			),
		},
		Help: map[string][]string{
			core.HelpEveryone: {
				"`/level [user]` — your level, XP and progress bar",
				"`/rank view [user]` — someone's rank card",
				"`/leaderboard` — the server leaderboard",
			},
			core.HelpOwner: {
				"`/rank change <user> <level> [xp]` — set someone's level",
				"`/rank addlevels` `removelevels` `addxp` `removexp` `setxp` `reset`",
				"`/rank xpmultiplier` `serverxp` `registerall` `giverandom` `resetall`",
			},
		},
		Events: []bot.EventListener{bot.NewListenerFunc(b.handleLeaderboardButton)},
		Message: func(guild snowflake.ID, m discord.Message, edited bool) bool {
			if !edited {
				b.HandleXP(guild, m)
			}
			return false
		},
	}
}

/* ---------------- XP for chatting ---------------- */

func (b *Ranking) HandleXP(guild snowflake.ID, m discord.Message) {
	// anti spam: same message twice in a row, or inside the cooldown -> no XP
	squashed := core.Truncate(strings.Join(strings.Fields(strings.ToLower(m.Content)), ""), 200)

	k := storage.Key(uint64(guild), uint64(m.Author.ID))
	cooldown := time.Duration(b.Cfg.XPCooldownSeconds * float64(time.Second))
	mult := b.DB.Settings(uint64(guild)).GlobalXPMultiplier
	var earned, gained int64
	e := b.DB.UpdateEntry(uint64(guild), uint64(m.Author.ID), core.Tag(m.Author), func(e *storage.Entry) {
		duplicate := squashed != "" && squashed == e.OldMessage
		e.OldMessage = squashed
		b.xpMu.Lock()
		last, seen := b.xpLast[k]
		tooSoon := seen && time.Since(last) < cooldown
		if !tooSoon && !duplicate {
			b.xpLast[k] = time.Now()
		}
		b.xpMu.Unlock()
		if tooSoon || duplicate {
			return
		}
		if amount := int64(math.Floor(float64(rand.IntN(5)+1) * mult * e.XPCounter)); amount > 0 {
			earned, gained = amount, e.AddPoints(amount)
		}
	})
	if earned == 0 {
		return
	}
	var has []snowflake.ID
	if m.Member != nil {
		has = m.Member.RoleIDs
	}
	roles := b.reward(guild, m.Author.ID, has, e.Level)
	if gained > 0 {
		b.sendLevelUp(m, e.Level-gained, e, roles)
	}
}

// levelUpFile draws the "LEVEL UP!" image.
func (b *Ranking) levelUpFile(u discord.User, oldLevel int64, e *storage.Entry) (*discord.File, error) {
	png, err := RenderLevelUp(LevelUpData{
		Name: core.GlobalOrUsername(u), Avatar: b.AvatarPNG(u),
		OldLevel: oldLevel, Level: e.Level, Points: e.Points, Needed: e.NeededPoints, Color: b.Cfg.Color(),
	})
	if err != nil {
		return nil, err
	}
	return discord.NewFile("LevelUp.png", "", bytes.NewReader(png)), nil
}

func levelUpText(u discord.User, e *storage.Entry, roles <-chan []string) string {
	return fmt.Sprintf("🎉 <@%d> leveled up to **level %s**!", u.ID, core.FmtNum(e.Level)) + newRoles(roles)
}

// sendLevelUp posts the "LEVEL UP!" image as a reply (a text embed if drawing fails).
func (b *Ranking) sendLevelUp(m discord.Message, oldLevel int64, e *storage.Entry, roles <-chan []string) {
	u := m.Author
	msg := discord.NewMessageCreate().WithMessageReferenceByID(m.ID).
		WithAllowedMentions(&discord.AllowedMentions{Users: []snowflake.ID{u.ID}})
	if f, err := b.levelUpFile(u, oldLevel, e); err == nil {
		msg = msg.WithContent(levelUpText(u, e, roles)).WithFiles(f)
	} else {
		embed := b.levelEmbed(u, e, "up")
		msg = msg.WithEmbeds(embed.WithDescription(embed.Description + newRoles(roles)))
	}
	if _, err := b.Client.Rest.CreateMessage(m.ChannelID, msg); err != nil {
		log.Printf("Level-up message failed: %v", err)
	}
}

func (b *Ranking) levelEmbed(u discord.User, e *storage.Entry, dir string) discord.Embed {
	return b.Embed(fmt.Sprintf("<@%d>, you've leveled %s to Level **`%s`**! (Points: `%s` / `%s`)",
		u.ID, dir, core.FmtNum(e.Level), core.FmtNum(e.Points), core.FmtNum(e.NeededPoints))).
		WithAuthor("Ranking of: "+core.Tag(u), "", core.AvatarURL(u))
}

/* ---------------- rank card ---------------- */

// rankCard is the answer to /rank view and /level.
func (b *Ranking) rankCard(guild snowflake.ID, u discord.User) core.Reply {
	e := b.DB.UpdateEntry(uint64(guild), uint64(u.ID), core.Tag(u), nil)
	rank := b.DB.RankPosition(uint64(guild), uint64(u.ID))
	png, err := RenderRankCard(CardData{Name: core.GlobalOrUsername(u), Discriminator: strings.TrimPrefix(core.Tag(u), u.Username), Avatar: b.AvatarPNG(u),
		Rank: rank, Level: e.Level, Points: e.Points, Needed: e.NeededPoints, Color: b.Cfg.Color()})
	embed := b.Embed("").WithTitle("Ranking of: " + u.Username)
	if err != nil {
		log.Printf("Rank card failed: %v", err)
		return core.Reply{Embeds: []discord.Embed{embed.WithDescription(fmt.Sprintf("**Rank:** #%d\n**Level:** %s\n**Points:** %s / %s",
			rank, core.FmtNum(e.Level), core.FmtNum(e.Points), core.FmtNum(e.NeededPoints)))}}
	}
	return core.Reply{Embeds: []discord.Embed{embed.WithImage("attachment://RankCard.png")},
		Files: []*discord.File{discord.NewFile("RankCard.png", "", bytes.NewReader(png))}}
}

/* ---------------- leaderboard ---------------- */

// leaderboardPage: the page and who may press its buttons live in the button
// ids, so no state is kept.
func (b *Ranking) leaderboardPage(guild snowflake.ID, page int, author snowflake.ID) (discord.Embed, []discord.LayoutComponent) {
	all := b.DB.SortedGuild(uint64(guild))
	shown := all[:min(len(all), b.Cfg.MaxLeaderboard())]
	pages := max((len(shown)+9)/10, 1)
	page = min(max(page, 0), pages-1)
	first := page * 10
	end := min(first+10, len(shown))

	desc := "Nobody has any points yet — start chatting!"
	if len(shown) > 0 {
		desc = fmt.Sprintf("Top %d/%d ranking:", end, len(all))
	}
	name := ""
	if g, ok := b.Client.Caches.Guild(guild); ok {
		name = g.Name
	}
	e := b.Embed(desc).WithTitle(name + " | Leaderboard").WithTimestamp(time.Now())
	for i, d := range shown[first:end] {
		who := d.UserTag
		if who == "" {
			who = d.User
		}
		e = e.AddField(fmt.Sprintf("**%d.** %s", first+i+1, who),
			fmt.Sprintf("**Points:** `%s` / `%s` | **Level:** `%s`", core.FmtNum(d.Points), core.FmtNum(d.NeededPoints), core.FmtNum(d.Level)), false)
	}
	if pages == 1 {
		return e, nil
	}
	row := discord.NewActionRow(
		discord.NewSecondaryButton("", fmt.Sprintf("lb:%d:%d", max(page-1, 0), author)).
			WithEmoji(discord.ComponentEmoji{Name: "⏪"}).WithDisabled(page == 0),
		discord.NewSecondaryButton(fmt.Sprintf("%d/%d", page+1, pages), "lb:page").WithDisabled(true),
		discord.NewSecondaryButton("", fmt.Sprintf("lb:%d:%d", page+1, author)).
			WithEmoji(discord.ComponentEmoji{Name: "⏩"}).WithDisabled(page+1 >= pages),
	)
	return e, []discord.LayoutComponent{row}
}

func parseLBButton(id string) (int, snowflake.ID, bool) {
	parts := strings.Split(id, ":")
	if len(parts) != 3 || parts[0] != "lb" {
		return 0, 0, false
	}
	page, err1 := strconv.Atoi(parts[1])
	author, err2 := strconv.ParseUint(parts[2], 10, 64)
	return page, snowflake.ID(author), err1 == nil && err2 == nil
}

func (b *Ranking) handleLeaderboardButton(e *events.ComponentInteractionCreate) {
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
}

/* ---------------- /level, /rank ---------------- */

// rankView: /level and /rank view.
func (b *Ranking) rankView(c *core.Ctx) {
	u, ok := c.Data.OptUser("user")
	if !ok {
		u = c.User
	}
	if u.Bot {
		c.Fail("Bots don't have levels.")
		return
	}
	c.Defer(false)
	c.Send(b.rankCard(c.Guild, u))
}

// finishEdit shows the result of an owner edit: the level-up image if
// they went up, otherwise their new rank card.
func (b *Ranking) finishEdit(c *core.Ctx, u discord.User, e *storage.Entry, text string, oldLevel int64, roles <-chan []string) {
	embeds := []discord.Embed{b.Embed(text)}
	if e.Level > oldLevel {
		if f, err := b.levelUpFile(u, oldLevel, e); err == nil {
			c.Send(core.Reply{Content: levelUpText(u, e, roles), Embeds: embeds, Files: []*discord.File{f}, Mention: u.ID})
			return
		}
		embeds = append(embeds, b.levelEmbed(u, e, "up"))
	} else if e.Level < oldLevel {
		embeds = append(embeds, b.levelEmbed(u, e, "down"))
	}
	card := b.rankCard(c.Guild, u)
	card.Embeds = append(embeds, card.Embeds...)
	c.Send(card)
}

func (b *Ranking) rank(c *core.Ctx) {
	g := c.Guild
	s := c.Sub()
	if s == "view" {
		b.rankView(c)
		return
	}
	if !c.OwnerOnly() {
		return
	}
	c.Defer(false)

	switch s {
	case "change", "addlevels", "removelevels", "addxp", "removexp", "setxp", "reset", "xpmultiplier":
		u := c.Data.User("user")
		res, err := b.EditRank(g, u, RankRequest{Action: s, Amount: c.Data.Int("amount"), Level: c.Data.Int("level"),
			XP: c.Data.Int("xp"), Multiplier: c.Data.Float("multiplier")})
		if err != nil || s == "xpmultiplier" {
			c.Result(res.Text, err)
			return
		}
		b.finishEdit(c, u, res.Entry, res.Text, res.Before, res.roles)
	default:
		if s == "resetall" && !c.Data.Bool("confirm") {
			c.OK("Nothing was reset. Run it again with `confirm: True` to reset everyone.")
			return
		}
		maxXP, ok := c.Data.OptInt("max")
		if !ok {
			maxXP = 5
		}
		c.Result(b.EditServerRanks(g, s, int64(maxXP), c.Data.Float("multiplier")))
	}
}

// RankRequest changes one person's rank, from /rank or the dashboard.
type RankRequest struct {
	Action            string // the /rank subcommand
	Amount, Level, XP int
	Multiplier        float64
	KeepXP            bool // when changing levels: keep their XP instead of starting at 0
}

type RankResult struct {
	Text   string
	Old    storage.Entry
	Entry  *storage.Entry
	Before int64 // their level before
	roles  <-chan []string
}

func (b *Ranking) EditRank(g snowflake.ID, u discord.User, r RankRequest) (RankResult, error) {
	if u.Bot {
		return RankResult{}, errors.New("bots don't have ranks")
	}
	tag, amount, level := core.Tag(u), int64(r.Amount), int64(r.Level)
	var text string
	var f func(*storage.Entry)
	switch r.Action {
	case "change":
		f = func(e *storage.Entry) { e.SetLevel(level); e.AddPoints(int64(r.XP)) }
		text = fmt.Sprintf("Set `%s` to level `%s`.", tag, core.FmtNum(level))
		if r.XP > 0 {
			text = fmt.Sprintf("Set `%s` to level `%s` with `%s` XP.", tag, core.FmtNum(level), core.FmtNum(int64(r.XP)))
		}
	case "setlevel": // dashboard only: "change" is the command for it
		f = func(e *storage.Entry) { e.ChangeLevel(level, r.KeepXP) }
		text = fmt.Sprintf("Set `%s` to level `%s`.", tag, core.FmtNum(level))
	case "addlevels":
		f = func(e *storage.Entry) { e.ChangeLevel(e.Level+min(amount, storage.MaxLevel), r.KeepXP) }
		text = fmt.Sprintf("Added `%s` level(s) to `%s`.", core.FmtNum(amount), tag)
	case "removelevels":
		f = func(e *storage.Entry) { e.ChangeLevel(e.Level-min(amount, storage.MaxLevel), r.KeepXP) }
		text = fmt.Sprintf("Removed `%s` level(s) from `%s`.", core.FmtNum(amount), tag)
	case "addxp":
		f = func(e *storage.Entry) { e.AddPoints(amount) }
		text = fmt.Sprintf("Added `%s` XP to `%s`.", core.FmtNum(amount), tag)
	case "removexp":
		f = func(e *storage.Entry) { e.RemovePoints(amount) }
		text = fmt.Sprintf("Removed `%s` XP from `%s`.", core.FmtNum(amount), tag)
	case "setxp":
		f = func(e *storage.Entry) { e.SetPoints(amount) }
		text = fmt.Sprintf("Set `%s` to `%s` XP.", tag, core.FmtNum(amount))
	case "reset":
		f = func(e *storage.Entry) { e.Reset() }
		text = fmt.Sprintf("Reset the rank of `%s`.", tag)
	case "xpmultiplier":
		f = func(e *storage.Entry) { e.XPCounter = r.Multiplier }
		text = fmt.Sprintf("`%s` now earns XP at `%gx` speed.", tag, r.Multiplier)
	default:
		return RankResult{}, errors.New("unknown action")
	}
	res := RankResult{Text: text}
	res.Entry = b.DB.UpdateEntry(uint64(g), uint64(u.ID), tag, func(e *storage.Entry) { res.Old, res.Before = *e, e.Level; f(e) })
	if r.Action == "reset" {
		res.Before = 1
	}
	if m, ok := b.Client.Caches.Member(g, u.ID); ok { // otherwise they get their roles when they write something
		res.roles = b.reward(g, u.ID, m.RoleIDs, res.Entry.Level)
	}
	return res, nil
}

// EditServerRanks: /rank serverxp, resetall, registerall and giverandom.
func (b *Ranking) EditServerRanks(g snowflake.ID, action string, maxXP int64, multiplier float64) (string, error) {
	switch action {
	case "serverxp":
		b.DB.UpdateSettings(uint64(g), func(s *storage.GuildSettings) { s.GlobalXPMultiplier = multiplier })
		return fmt.Sprintf("Everyone in this server now earns XP at `%gx` speed.", multiplier), nil
	case "resetall":
		n := b.DB.UpdateGuild(uint64(g), func(e *storage.Entry) { e.Reset() })
		return fmt.Sprintf("Reset the rank of `%d` members.", n), nil
	case "registerall":
		maxXP = 0
	case "giverandom":
	default:
		return "", errors.New("unknown action")
	}
	count := 0
	var after snowflake.ID
	for {
		members, err := b.Client.Rest.GetMembers(g, 1000, after)
		if err != nil {
			return "", err
		}
		for _, m := range members {
			if m.User.Bot {
				continue
			}
			b.DB.UpdateEntry(uint64(g), uint64(m.User.ID), core.Tag(m.User), func(e *storage.Entry) {
				if maxXP > 0 {
					e.AddPoints(rand.Int64N(maxXP) + 1)
				}
			})
			count++
		}
		if len(members) < 1000 {
			break
		}
		after = members[len(members)-1].User.ID
	}
	if maxXP > 0 {
		return fmt.Sprintf("Gave `%d` members between 1 and %s XP.", count, core.FmtNum(maxXP)), nil
	}
	return fmt.Sprintf("Added `%d` members to the ranking.", count), nil
}
