package core_test

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

const prize = 600000000000000020

// Every role that must not be given out, when it's chosen and when it's given:
// it's fine at first and becomes risky later.
func TestRolesThatCantBeGiven(t *testing.T) {
	role := func(change func(*discord.Role)) func(*testing.T, *core.Bot) {
		return func(_ *testing.T, b *core.Bot) {
			r, _ := b.Client.Caches.Role(coretest.Guild, prize)
			change(&r)
			b.Client.Caches.AddRole(r)
		}
	}
	cases := map[string]struct {
		want   string
		change func(*testing.T, *core.Bot)
	}{
		"deleted":   {"isn't in this server", func(_ *testing.T, b *core.Bot) { b.Client.Caches.RemoveRole(coretest.Guild, prize) }},
		"a bot's":   {"belongs to a bot", role(func(r *discord.Role) { r.Managed = true })},
		"a booster": {"belongs to a bot", role(func(r *discord.Role) { r.Tags = &discord.RoleTag{} })},
		"as high":   {"isn't below my highest role", role(func(r *discord.Role) { r.Position = 10 })},
		"higher":    {"isn't below my highest role", role(func(r *discord.Role) { r.Position = 11 })},
		"moderator": {"it's a moderator role", func(_ *testing.T, b *core.Bot) {
			b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.ModRoles = []snowflake.ID{prize} })
		}},
		"in a channel": {"in #general it has the right **Manage Messages**", func(t *testing.T, b *core.Bot) {
			coretest.AddChannel(t, b, coretest.Guild, coretest.Channel, "general", `{"id":"600000000000000020","type":0,"allow":"8192","deny":"0"}`)
		}},
		"without Manage Roles": {"I need the Manage Roles", func(_ *testing.T, b *core.Bot) {
			coretest.AddRole(b, 600000000000000010, "potato", 10, 0)
			coretest.AddRole(b, coretest.Guild, "@everyone", 0, 0)
		}},
	}
	for _, p := range []discord.Permissions{discord.PermissionAdministrator, discord.PermissionManageChannels, discord.PermissionManageGuild,
		discord.PermissionManageMessages, discord.PermissionManageNicknames, discord.PermissionManageRoles, discord.PermissionManageWebhooks,
		discord.PermissionManageGuildExpressions, discord.PermissionManageEvents, discord.PermissionManageThreads, discord.PermissionKickMembers,
		discord.PermissionBanMembers, discord.PermissionModerateMembers, discord.PermissionMentionEveryone, discord.PermissionViewAuditLog,
		discord.PermissionMuteMembers, discord.PermissionDeafenMembers, discord.PermissionMoveMembers,
		discord.PermissionPinMessages, discord.PermissionBypassSlowmode} {
		cases[p.String()] = struct {
			want   string
			change func(*testing.T, *core.Bot)
		}{"it has the right **" + p.String() + "**", role(func(r *discord.Role) { r.Permissions = p | discord.PermissionSendMessages })}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b, calls := coretest.Discord(t)
			coretest.RaiseBot(b)
			coretest.AddRole(b, prize, "Prize", 9, discord.PermissionSendMessages|discord.PermissionViewChannel)
			if err := b.ChooseRole(coretest.Guild, prize); err != nil {
				t.Fatalf("a harmless role: %v", err)
			}
			if err := b.GiveRole(coretest.Guild, coretest.Member, prize, "x"); err != nil || !strings.Contains(strings.Join(calls(), ""), "PUT /guilds/100000000000000001/members/200000000000000003/roles/600000000000000020") {
				t.Fatalf("giving a harmless role: %v", err)
			}
			c.change(t, b)
			for what, err := range map[string]error{"choosing": b.ChooseRole(coretest.Guild, prize), "giving": b.GiveRole(coretest.Guild, coretest.Member, prize, "x")} {
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("%s: %v", what, err)
				}
			}
			if !strings.Contains(b.RoleProblem(coretest.Guild, prize), c.want) {
				t.Errorf("the dashboard says %q", b.RoleProblem(coretest.Guild, prize))
			}
			if got := calls(); len(got) > 0 {
				t.Errorf("asked Discord: %v", got)
			}
		})
	}
	b, _ := coretest.Discord(t)
	coretest.RaiseBot(b)
	if err := b.ChooseRole(coretest.Guild, coretest.Guild); err == nil || !strings.Contains(err.Error(), "@everyone") {
		t.Errorf("@everyone: %v", err)
	}
	b.Client.Caches.AddRole(discord.Role{ID: 7, GuildID: coretest.Other, Name: "elsewhere"})
	if b.ChooseRole(coretest.Guild, 7) == nil {
		t.Error("a role of another server")
	}
}

// What Discord refuses is logged once and shown until the role is chosen again.
func TestRoleRefusedByDiscord(t *testing.T) {
	b, _ := coretest.Discord(t)
	coretest.RaiseBot(b)
	coretest.AddRole(b, prize, "Prize", 1, 0)
	status, code := 403, `{"code":50013,"message":"Missing Permissions"}`
	coretest.Answer(b, func(call string) (int, string) { return status, code })
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	for range 3 {
		if b.GiveRole(coretest.Guild, coretest.Member, prize, "x") == nil {
			t.Error("no error")
		}
	}
	if n := strings.Count(out.String(), "Missing Permissions"); n != 1 || !b.RoleFailed(prize) || !strings.Contains(b.RoleProblem(coretest.Guild, prize), "Missing Permissions") {
		t.Errorf("logged %d times, problem %q", n, b.RoleProblem(coretest.Guild, prize))
	}
	if err := b.ChooseRole(coretest.Guild, prize); err != nil || b.RoleFailed(prize) || b.RoleProblem(coretest.Guild, prize) != "" {
		t.Errorf("after choosing it again: %v %q", err, b.RoleProblem(coretest.Guild, prize))
	}
	status, code = 404, `{"code":10007,"message":"Unknown Member"}`
	if b.GiveRole(coretest.Guild, coretest.Member, prize, "x") == nil || b.RoleFailed(prize) {
		t.Error("someone who left isn't the role's fault")
	}
}
