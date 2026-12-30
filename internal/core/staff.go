package core

// Who may moderate, and whom. This is the only place that decides it: every
// command goes through mayRun, everyone it's used on through Target, and every
// channel through Sees. Nothing is remembered from last time. The dashboard only
// lets the bot's owner moderate.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/storage"
)

// Actor is who does something in a server. The empty Actor may do nothing: it's
// the swear filter.
type Actor struct {
	discord.Member
	Owner bool // the bot's owner, who may do everything
}

// Why is the reason for Discord's audit log, which only knows the bot did it.
func (a Actor) Why(reason string) rest.RequestOpt {
	who := cmp.Or(Tag(a.User), "the bot's owner")
	if a.User.ID != 0 {
		who += fmt.Sprintf(" (%d)", a.User.ID)
	}
	if reason != "" {
		who += ": " + reason
	}
	return rest.WithReason(Truncate(who, 512)) // the name comes first, so it's never cut off
}

func anyOf(ids, list []snowflake.ID) bool {
	return slices.ContainsFunc(ids, func(id snowflake.ID) bool { return slices.Contains(list, id) })
}

func (b *Bot) isMod(guild snowflake.ID, by Actor) bool {
	return by.Owner || anyOf(by.RoleIDs, b.DB.Settings(uint64(guild)).ModRoles)
}

// mayRun refuses whoever a command isn't for.
func (c *Ctx) mayRun(cmd Command) bool {
	switch {
	case !cmd.Owner:
		return true
	case !slices.Contains(cmd.Mods, c.Sub()):
		return c.OwnerOnly()
	case c.b.isMod(c.Guild, c.By):
		return true
	}
	c.Fail("⛔ Only moderators and the bot owner can use this command.")
	return false
}

// Sees: may whoever asks see the channel that OptChannel(name) returns? Discord
// sends their permissions there along with the command.
func (c *Ctx) Sees(name string) bool {
	if c.By.Owner {
		return true
	}
	if ch, ok := c.Data.OptChannel(name); ok {
		return ch.Permissions.Has(discord.PermissionViewChannel)
	}
	m := c.Event.Member()
	return m != nil && m.Permissions.Has(discord.PermissionViewChannel)
}

// Target returns the member to moderate, if by may do that. Discord compares the
// target only with the bot, so a moderator is compared here, with what Discord
// says right now.
func (b *Bot) Target(guild snowflake.ID, by Actor, id snowflake.ID) (discord.User, error) {
	refuse := func(why string) (discord.User, error) { return discord.User{}, errors.New(why) }
	switch {
	case b.IsOwner(id):
		return refuse("You can't use that on the bot owner.")
	case id == b.Client.ID():
		return refuse("I can't do that to myself.")
	}
	m, err := b.Client.Rest.GetMember(guild, id)
	if err != nil {
		return refuse("That user isn't in this server.")
	}
	if by.Owner {
		return m.User, nil
	}
	const unknown = "I couldn't check their roles, so I left them alone. Try it again."
	g, err := b.Client.Rest.GetGuild(guild, false)
	if err != nil {
		return refuse(unknown)
	}
	mine, _, ok := highest(g.Roles, by.RoleIDs)
	theirs, admin, ok2 := highest(g.Roles, m.RoleIDs)
	switch {
	case !ok || !ok2:
		return refuse(unknown)
	case id == by.User.ID:
		return refuse("You can't use that on yourself.")
	case id == g.OwnerID:
		return refuse("You can't use that on the server's owner.")
	case admin:
		return refuse("You can't use that on an administrator.")
	case anyOf(m.RoleIDs, b.DB.Settings(uint64(guild)).ModRoles):
		return refuse("You can't use that on another moderator.")
	case theirs >= mine:
		return refuse("You can't use that on someone whose highest role isn't below yours.")
	}
	return m.User, nil
}

// highest is the position of someone's highest role, and whether they're an
// administrator. ok is false if one of their roles isn't in the list.
func highest(all []discord.Role, ids []snowflake.ID) (top int, admin, ok bool) {
	found := 0
	for _, r := range all {
		if slices.Contains(ids, r.ID) {
			found++
			top = max(top, r.Position)
			admin = admin || r.Permissions.Has(discord.PermissionAdministrator)
		}
	}
	return top, admin, found == len(ids)
}

/* ---------------- choosing them ---------------- */

// SetStaff changes who can moderate a server (action add or remove, with a role)
// or where that's logged (action log, with a channel; 0 = nowhere). Only for the
// bot's owner: /staff and the dashboard check that.
func (b *Bot) SetStaff(guild snowflake.ID, by Actor, action string, id snowflake.ID) (string, error) {
	role, exists := b.Client.Caches.Role(guild, id)
	_, loaded := b.Client.Caches.Role(guild, guild)
	old := b.DB.Settings(uint64(guild))
	chosen := slices.Contains(old.ModRoles, id)
	var text, what string
	switch action {
	case "add":
		switch {
		case id == guild:
			return "", errors.New("@everyone can't be moderators: that's the whole server.")
		case !exists:
			return "", errors.New("That role isn't in this server (anymore).")
		case role.Managed || role.Tags != nil: // Discord or an app gives these out
			return "", errors.New("That role belongs to a bot or an integration. Choose one that you give to people yourself.")
		case chosen:
			return "", errors.New("That role can moderate already.")
		case b.givenBy(old, id) != "":
			return "", fmt.Errorf("The bot gives that role to people itself, with %s. Take it out there first, or they'd all become moderators.", b.givenBy(old, id))
		}
		text = fmt.Sprintf("**%s** can moderate this server now. Anyone who can give people that role can make moderators.", role.Name)
		what = "👮 New moderator role: " + Clean(role.Name, 100)
	case "remove":
		name := cmp.Or(role.Name, "a deleted role")
		if !chosen {
			return "", errors.New("That role isn't a moderator role.")
		}
		text = fmt.Sprintf("**%s** can't moderate this server anymore.", name)
		what = "👮 Not a moderator role anymore: " + Clean(name, 100)
	case "log":
		text, what = "The moderation log is off.", "📋 Moderation log switched off"
		if id != 0 {
			ch, ok := b.Client.Caches.Channel(id)
			if _, chat := ch.(discord.GuildMessageChannel); !ok || !chat || ch.GuildID() != guild {
				return "", errors.New("That channel isn't in this server (anymore), or nobody can write in it.")
			}
			if !b.canLog(ch) {
				return "", fmt.Errorf("I can't post in <#%d>. I need **View Channel**, **Send Messages** and **Embed Links** there.", id)
			}
			text, what = fmt.Sprintf("Moderation is logged in <#%d> now.", id), "📋 The moderation log is in this channel now"
			if b.everyoneSees(ch) {
				text += "\n⚠️ " + publicLog
			}
		}
	default:
		return "", errors.New("unknown action")
	}
	b.DB.UpdateSettings(uint64(guild), func(s *storage.GuildSettings) {
		s.ModRoles = slices.DeleteFunc(s.ModRoles, func(r snowflake.ID) bool {
			_, there := b.Client.Caches.Role(guild, r)
			return r == id || loaded && !there // deleted roles go too
		})
		switch action {
		case "add":
			s.ModRoles = append(s.ModRoles, id)
		case "log":
			s.LogChannel = id
		}
	})
	// "switched off" goes to the channel that was the log until now
	b.postLog(cmp.Or(b.DB.Settings(uint64(guild)).LogChannel, old.LogChannel), LogEntry{What: what, By: by})
	return text, nil
}

const publicLog = "Everyone in the server can read the log channel. Make it private."

func (b *Bot) canLog(ch discord.GuildChannel) bool {
	perms, _ := b.BotPermsIn(ch.GuildID(), ch.ID())
	return perms.Has(discord.PermissionViewChannel, discord.PermissionSendMessages, discord.PermissionEmbedLinks)
}

func (b *Bot) everyoneSees(ch discord.GuildChannel) bool {
	nobody := discord.Member{GuildID: ch.GuildID()} // has only what @everyone has
	return b.Client.Caches.MemberPermissionsInChannel(ch, nobody).Has(discord.PermissionViewChannel)
}

// StaffWarnings is what's wrong with the moderator roles and the log channel.
func (b *Bot) StaffWarnings(guild snowflake.ID) []string {
	out := []string{}
	s := b.DB.Settings(uint64(guild))
	for _, id := range s.ModRoles {
		if _, ok := b.Client.Caches.Role(guild, id); !ok {
			out = append(out, "A moderator role was deleted. Nobody can moderate with it anymore.")
			break
		}
	}
	if s.LogChannel != 0 {
		ch, ok := b.Client.Caches.Channel(s.LogChannel)
		switch {
		case !ok:
			out = append(out, "The log channel was deleted, so nothing is logged. Choose another one.")
		case !b.canLog(ch):
			out = append(out, "I can't post in the log channel. I need View Channel, Send Messages and Embed Links there.")
		case b.everyoneSees(ch):
			out = append(out, publicLog)
		}
	}
	return out
}

// staff is /staff. The answers are private: it's nobody else's business.
func (b *Bot) staff(c *Ctx) {
	var text string
	var err error
	switch s := c.Sub(); s {
	case "add", "remove":
		text, err = b.SetStaff(c.Guild, c.By, s, c.Data.Snowflake("role"))
	case "log":
		text, err = b.SetStaff(c.Guild, c.By, s, c.Data.Snowflake("channel"))
	case "show":
		set := b.DB.Settings(uint64(c.Guild))
		roles, channel := "nobody yet, only you can moderate", "off"
		if len(set.ModRoles) > 0 {
			var names []string
			for _, id := range set.ModRoles {
				names = append(names, fmt.Sprintf("<@&%d>", id))
			}
			roles = strings.Join(names, " ")
		}
		if set.LogChannel != 0 {
			channel = fmt.Sprintf("<#%d>", set.LogChannel)
		}
		text = fmt.Sprintf("**Log channel:** %s\n", channel)
		for _, w := range b.StaffWarnings(c.Guild) {
			text += "⚠️ " + w + "\n"
		}
		text = Truncate(text+"**Moderator roles:** "+roles, 4096)
	default:
		return
	}
	if err != nil {
		c.Fail(err.Error())
		return
	}
	c.Send(Reply{Embeds: []discord.Embed{b.Embed(text)}, Ephemeral: true})
}
