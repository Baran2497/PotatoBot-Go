package main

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
	"time"
	"unicode"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

const maxPointsEdit = 1_000_000_000

/* ---------------- XP for chatting ---------------- */

func (b *Bot) HandleXP(guild snowflake.ID, m discord.Message) {
	// anti spam: same message twice in a row, or inside the cooldown -> no XP
	squashed := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, strings.ToLower(m.Content))
	squashed = Truncate(squashed, 200)

	k := key(uint64(guild), uint64(m.Author.ID))
	cooldown := time.Duration(b.Cfg.XPCooldownSeconds * float64(time.Second))
	mult := b.DB.Settings(uint64(guild)).GlobalXPMultiplier
	var gained int64
	e := b.DB.UpdateEntry(uint64(guild), uint64(m.Author.ID), Tag(m.Author), func(e *Entry) {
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
			gained = e.AddPoints(amount)
		}
	})
	if gained > 0 {
		b.sendLevelUp(m, m.Author, e.Level-gained, e)
	}
}

// levelUpFile draws the "LEVEL UP!" image.
func (b *Bot) levelUpFile(u discord.User, oldLevel int64, e *Entry) (*discord.File, error) {
	png, err := RenderLevelUp(LevelUpData{
		Name: GlobalOrUsername(u), Avatar: b.AvatarPNG(u),
		OldLevel: oldLevel, Level: e.Level, Points: e.Points, Needed: e.NeededPoints, Color: b.Cfg.Color(),
	})
	if err != nil {
		return nil, err
	}
	return discord.NewFile("LevelUp.png", "", bytes.NewReader(png)), nil
}

func levelUpText(u discord.User, e *Entry) string {
	return fmt.Sprintf("🎉 <@%d> leveled up to **level %s**!", u.ID, FmtNum(e.Level))
}

// sendLevelUp posts the "LEVEL UP!" image as a reply (a text embed if drawing fails).
func (b *Bot) sendLevelUp(m discord.Message, u discord.User, oldLevel int64, e *Entry) {
	msg := discord.NewMessageCreate().WithMessageReferenceByID(m.ID).
		WithAllowedMentions(&discord.AllowedMentions{Users: []snowflake.ID{u.ID}})
	if f, err := b.levelUpFile(u, oldLevel, e); err == nil {
		msg = msg.WithContent(levelUpText(u, e)).WithFiles(f)
	} else {
		msg = msg.WithEmbeds(b.levelEmbed(u, e, "up"))
	}
	if _, err := b.Client.Rest.CreateMessage(m.ChannelID, msg); err != nil {
		log.Printf("Level-up message failed: %v", err)
	}
}

func (b *Bot) levelEmbed(u discord.User, e *Entry, dir string) discord.Embed {
	return b.Embed(fmt.Sprintf("<@%d>, you've leveled %s to Level **`%s`**! (Points: `%s` / `%s`)",
		u.ID, dir, FmtNum(e.Level), FmtNum(e.Points), FmtNum(e.NeededPoints))).
		WithAuthor("Ranking of: "+Tag(u), "", AvatarURL(u))
}

/* ---------------- rank card ---------------- */

// RankCard builds the rank card message (used by /rank and /level).
func (b *Bot) RankCard(guild snowflake.ID, u discord.User) (discord.Embed, *discord.File) {
	avatar := b.AvatarPNG(u)
	e := b.DB.UpdateEntry(uint64(guild), uint64(u.ID), Tag(u), nil)
	rank := b.DB.RankPosition(uint64(guild), uint64(u.ID))
	disc := ""
	if u.Discriminator != "" && u.Discriminator != "0" {
		disc = "#" + u.Discriminator
	}
	title := "Ranking of: " + u.Username
	png, err := RenderRankCard(CardData{Name: GlobalOrUsername(u), Discriminator: disc, Avatar: avatar, Rank: rank,
		Level: e.Level, Points: e.Points, Needed: e.NeededPoints, Color: b.Cfg.Color()})
	if err != nil {
		log.Printf("Rank card failed: %v", err)
		return b.Embed(fmt.Sprintf("**Rank:** #%d\n**Level:** %s\n**Points:** %s / %s", rank, FmtNum(e.Level),
			FmtNum(e.Points), FmtNum(e.NeededPoints))).WithTitle(title), nil
	}
	return b.Embed("").WithTitle(title).WithImage("attachment://RankCard.png"),
		discord.NewFile("RankCard.png", "", bytes.NewReader(png))
}

/* ---------------- leaderboard ---------------- */

// leaderboardPage: the page and who may press its buttons live in the button
// ids, so no state is kept.
func (b *Bot) leaderboardPage(guild snowflake.ID, page int, author snowflake.ID) (discord.Embed, []discord.LayoutComponent) {
	all := b.DB.SortedGuild(uint64(guild))
	shown := all[:min(len(all), b.Cfg.MaxLeaderboard())]
	pages := max((len(shown)+9)/10, 1)
	page = min(max(page, 0), pages-1)
	chunk := shown[min(page*10, len(shown)):min((page+1)*10, len(shown))]

	desc := "Nobody has any points yet — start chatting!"
	if len(chunk) > 0 {
		desc = fmt.Sprintf("Top %d/%d ranking:", min((page+1)*10, len(shown)), len(all))
	}
	name := ""
	if g, ok := b.Client.Caches.Guild(guild); ok {
		name = g.Name
	}
	e := b.Embed(desc).WithTitle(name + " | Leaderboard").WithTimestamp(time.Now())
	for j, d := range chunk {
		who := d.UserTag
		if who == "" {
			who = d.User
		}
		e = e.AddField(fmt.Sprintf("**%d.** %s", page*10+j+1, who),
			fmt.Sprintf("**Points:** `%s` / `%s` | **Level:** `%s`", FmtNum(d.Points), FmtNum(d.NeededPoints), FmtNum(d.Level)), false)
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

/* ---------------- /level, /rank ---------------- */

// rankView: /level and /rank view.
func (c *SCtx) rankView() {
	u, ok := c.OptUser("user")
	if !ok {
		u = c.user
	}
	if u.Bot {
		c.Fail("Bots don't have levels.")
		return
	}
	c.Defer(false)
	embed, file := c.b.RankCard(c.guild, u)
	r := reply{embeds: []discord.Embed{embed}}
	if file != nil {
		r.files = []*discord.File{file}
	}
	c.Send(r)
}

// finishEdit shows the result of an owner edit: the level-up image if
// they went up, otherwise their new rank card.
func (c *SCtx) finishEdit(u discord.User, e *Entry, text string, oldLevel int64) {
	b := c.b
	embeds := []discord.Embed{b.Embed(text)}
	if e.Level > oldLevel {
		if f, err := b.levelUpFile(u, oldLevel, e); err == nil {
			c.Send(reply{content: levelUpText(u, e), embeds: embeds, files: []*discord.File{f}, mention: u.ID})
			return
		}
		embeds = append(embeds, b.levelEmbed(u, e, "up"))
	} else if e.Level < oldLevel {
		embeds = append(embeds, b.levelEmbed(u, e, "down"))
	}
	card, file := b.RankCard(c.guild, u)
	r := reply{embeds: append(embeds, card)}
	if file != nil {
		r.files = []*discord.File{file}
	}
	c.Send(r)
}

func (c *SCtx) rank() {
	b, g := c.b, c.guild
	s := c.Sub()
	if s == "view" {
		c.rankView()
		return
	}
	if !c.OwnerOnly() {
		return
	}
	c.Defer(false)

	switch s {
	case "change", "addlevels", "removelevels", "addxp", "removexp", "setxp", "reset", "xpmultiplier":
		u, _ := c.OptUser("user")
		if u.Bot {
			c.Send(reply{embeds: []discord.Embed{b.ErrEmbed(errors.New("bots don't have ranks"))}})
			return
		}
		tag := Tag(u)
		amount, _ := c.OptInt("amount")
		var before int64
		var text string
		edit := func(f func(*Entry)) *Entry {
			return b.DB.UpdateEntry(uint64(g), uint64(u.ID), tag, func(e *Entry) { before = e.Level; f(e) })
		}
		var e *Entry
		switch s {
		case "change":
			level, _ := c.OptInt("level")
			xp, _ := c.OptInt("xp")
			e = edit(func(e *Entry) { e.SetLevel(int64(level)); e.AddPoints(int64(xp)) })
			text = fmt.Sprintf("Set `%s` to level `%s`.", tag, FmtNum(int64(level)))
			if xp > 0 {
				text = fmt.Sprintf("Set `%s` to level `%s` with `%s` XP.", tag, FmtNum(int64(level)), FmtNum(int64(xp)))
			}
		case "addlevels":
			e = edit(func(e *Entry) { e.SetLevel(e.Level + int64(amount)) })
			text = fmt.Sprintf("Added `%s` level(s) to `%s`.", FmtNum(int64(amount)), tag)
		case "removelevels":
			e = edit(func(e *Entry) { e.SetLevel(e.Level - int64(amount)) })
			text = fmt.Sprintf("Removed `%s` level(s) from `%s`.", FmtNum(int64(amount)), tag)
		case "addxp":
			e = edit(func(e *Entry) { e.AddPoints(int64(amount)) })
			text = fmt.Sprintf("Added `%s` XP to `%s`.", FmtNum(int64(amount)), tag)
		case "removexp":
			e = edit(func(e *Entry) { e.RemovePoints(int64(amount)) })
			text = fmt.Sprintf("Removed `%s` XP from `%s`.", FmtNum(int64(amount)), tag)
		case "setxp":
			e = edit(func(e *Entry) { e.SetPoints(int64(amount)) })
			text = fmt.Sprintf("Set `%s` to `%s` XP.", tag, FmtNum(int64(amount)))
		case "reset":
			e = edit(func(e *Entry) { e.Reset() })
			before = 1
			text = fmt.Sprintf("Reset the rank of `%s`.", tag)
		case "xpmultiplier":
			m, _ := c.data.OptFloat("multiplier")
			edit(func(e *Entry) { e.XPCounter = m })
			c.OK(fmt.Sprintf("`%s` now earns XP at `%gx` speed.", tag, m))
			return
		}
		c.finishEdit(u, e, text, before)

	case "serverxp":
		m, _ := c.data.OptFloat("multiplier")
		b.DB.UpdateSettings(uint64(g), func(s *GuildSettings) { s.GlobalXPMultiplier = m })
		c.OK(fmt.Sprintf("Everyone in this server now earns XP at `%gx` speed.", m))

	case "resetall":
		if confirm, _ := c.data.OptBool("confirm"); !confirm {
			c.OK("Nothing was reset. Run it again with `confirm: True` to reset everyone.")
			return
		}
		n := b.DB.UpdateGuild(uint64(g), func(e *Entry) { e.Reset() })
		c.OK(fmt.Sprintf("Reset the rank of `%d` members.", n))

	case "registerall", "giverandom":
		var maxXP int64
		if s == "giverandom" {
			maxXP = 5
			if n, ok := c.OptInt("max"); ok {
				maxXP = int64(n)
			}
		}
		count := 0
		var after snowflake.ID
		for {
			members, err := b.Client.Rest.GetMembers(g, 1000, after)
			if err != nil {
				c.Send(reply{embeds: []discord.Embed{b.ErrEmbed(err)}})
				return
			}
			for _, m := range members {
				if m.User.Bot {
					continue
				}
				b.DB.UpdateEntry(uint64(g), uint64(m.User.ID), Tag(m.User), func(e *Entry) {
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
			c.OK(fmt.Sprintf("Gave `%d` members between 1 and %s XP.", count, FmtNum(maxXP)))
		} else {
			c.OK(fmt.Sprintf("Added `%d` members to the ranking.", count))
		}
	}
}
