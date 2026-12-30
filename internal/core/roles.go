package core

// The roles that features give out: level rewards, the role for new members and
// the pick-your-own roles. This is the only place that decides whether the bot may
// give one, when the owner chooses it and again every time it's given.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/storage"
)

// risky rights would make a moderator of whoever gets the role.
const risky = discord.PermissionAdministrator | discord.PermissionManageChannels | discord.PermissionManageGuild |
	discord.PermissionManageMessages | discord.PermissionManageNicknames | discord.PermissionManageRoles |
	discord.PermissionManageWebhooks | discord.PermissionManageGuildExpressions | discord.PermissionManageEvents |
	discord.PermissionManageThreads | discord.PermissionPinMessages | discord.PermissionBypassSlowmode | discord.PermissionKickMembers | discord.PermissionBanMembers |
	discord.PermissionModerateMembers | discord.PermissionMentionEveryone | discord.PermissionViewAuditLog |
	discord.PermissionMuteMembers | discord.PermissionDeafenMembers | discord.PermissionMoveMembers

// CanGive says why a role can't be given to people, as things are right now.
func (b *Bot) CanGive(guild, id snowflake.ID) error {
	if id == guild {
		return errors.New("@everyone can't be given to anyone: everybody has it.")
	}
	role, ok := b.Client.Caches.Role(guild, id)
	if !ok {
		return errors.New("That role isn't in this server (anymore).")
	}
	refuse := func(why string, args ...any) error {
		return fmt.Errorf("I can't give people **%s**: %s", Clean(role.Name, 100), fmt.Sprintf(why, args...))
	}
	me, ok := b.Client.Caches.SelfMember(guild)
	top := 0
	for _, r := range b.Client.Caches.MemberRoles(me) {
		top = max(top, r.Position)
	}
	switch {
	case !ok:
		return refuse("I haven't finished loading this server yet. Try again in a moment.")
	case role.Managed || role.Tags != nil:
		return refuse("it belongs to a bot or an integration.")
	case slices.Contains(b.DB.Settings(uint64(guild)).ModRoles, id):
		return refuse("it's a moderator role.")
	case role.Permissions&risky != 0:
		return refuse("it has the right **%s**.", firstOf(role.Permissions&risky))
	case !b.Client.Caches.MemberPermissions(me).Has(discord.PermissionManageRoles):
		return refuse("I need the Manage Roles permission.")
	case role.Position >= top:
		return refuse("it isn't below my highest role. Move my role up in the server's settings.")
	}
	for ch := range b.Client.Caches.ChannelsForGuild(guild) { // a channel can give a role more rights
		if o, _ := ch.PermissionOverwrites().Role(id); o.Allow&risky != 0 {
			return refuse("in #%s it has the right **%s**.", Clean(ch.Name(), 100), firstOf(o.Allow&risky))
		}
	}
	return nil
}

func firstOf(p discord.Permissions) discord.Permissions { return p & -p }

// ChooseRole is CanGive for a role the owner has just chosen: it also forgets that
// Discord refused it before.
func (b *Bot) ChooseRole(guild, id snowflake.ID) error {
	err := b.CanGive(guild, id)
	if err == nil {
		b.roleMu.Lock()
		delete(b.roleFails, id)
		b.roleMu.Unlock()
	}
	return err
}

type roleFail struct {
	why string
	at  time.Time // when Discord refused; zero = CanGive did
}

// GiveRole gives someone a role, if CanGive allows it. What goes wrong is logged
// once, not for everyone who should have got it.
func (b *Bot) GiveRole(guild, user, role snowflake.ID, reason string) error {
	var at time.Time
	err := b.CanGive(guild, role)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err = b.Client.Rest.AddMemberRole(guild, user, role, rest.WithReason(reason), rest.WithCtx(ctx))
		if rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMember) {
			return err // they left: nothing is wrong with the role
		}
		if err != nil {
			name := "a role"
			if r, ok := b.Client.Caches.Role(guild, role); ok {
				name = "**" + Clean(r.Name, 100) + "**"
			}
			at, err = time.Now(), fmt.Errorf("Discord didn't let me give people %s: %s", name, Clean(err.Error(), 200))
		}
	}
	b.roleMu.Lock()
	defer b.roleMu.Unlock()
	if err == nil {
		delete(b.roleFails, role)
		return nil
	}
	if _, known := b.roleFails[role]; !known {
		log.Printf("Role %d in server %d: %v", role, guild, err)
	}
	b.roleFails[role] = roleFail{err.Error(), at}
	return err
}

// RoleProblem is why people don't get a role that was chosen, for the dashboard.
func (b *Bot) RoleProblem(guild, id snowflake.ID) string {
	if err := b.CanGive(guild, id); err != nil {
		return err.Error()
	}
	b.roleMu.Lock()
	defer b.roleMu.Unlock()
	if f := b.roleFails[id]; !f.at.IsZero() {
		return f.why
	}
	return ""
}

// RoleFailed: did Discord refuse to give this role a moment ago? Then it isn't
// worth asking again for every message.
func (b *Bot) RoleFailed(id snowflake.ID) bool {
	b.roleMu.Lock()
	defer b.roleMu.Unlock()
	return time.Since(b.roleFails[id].at) < 10*time.Minute
}

// givenBy is the feature that gives out a role, "" = none.
func (b *Bot) givenBy(s storage.GuildSettings, id snowflake.ID) string {
	switch {
	case b.Cfg.On("ranking") && slices.ContainsFunc(s.Rewards, func(r storage.Reward) bool { return r.Role == id }):
		return "the level rewards"
	case b.Cfg.On("welcome") && s.NewRole == id:
		return "the role for new members"
	case b.Cfg.On("roles") && s.RoleMenu != nil && slices.Contains(s.RoleMenu.Roles, id):
		return "the pick-your-own roles"
	}
	return ""
}
