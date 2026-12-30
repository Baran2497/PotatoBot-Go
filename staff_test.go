package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

// Every command and subcommand, by everyone. A new one that isn't in these lists
// must be for the owner only.
func TestWhoMayUseWhat(t *testing.T) {
	everyone := strings.Split("help ping facts level leaderboard play pause resume skip stop leave queue nowplaying shuffle remove volume panel,rank view,playlist save,playlist play,playlist list,playlist delete,remind me,remind list,remind delete", ",")
	everyone = append(strings.Fields(everyone[0]), everyone[1:]...)
	moderators := []string{"lockdown", "mod kick", "mod ban", "mod unban", "mod timeout", "mod untimeout", "mod purge", "mod slowmode", "mod lock", "mod unlock", "mod warn", "mod history", "mod unwarn",
		"filter warnings", "filter clearwarnings"}

	plain, calls := coretest.Discord(t)
	b := newApp(plain)
	b.HTTP = &http.Client{Transport: offline{}}
	coretest.AddModerator(b.Bot)
	var all []string
	for _, d := range b.SlashDefinitions() {
		c := d.(discord.SlashCommandCreate)
		subs := 0
		for _, o := range c.Options {
			if s, ok := o.(discord.ApplicationCommandOptionSubCommand); ok {
				all = append(all, c.Name+" "+s.Name)
				subs++
			}
		}
		if subs == 0 {
			all = append(all, c.Name)
		}
	}
	for _, c := range append(slices.Clone(everyone), moderators...) {
		if !slices.Contains(all, c) {
			t.Errorf("there's no /%s", c)
		}
	}
	check := func(who string, by snowflake.ID, allowed ...string) {
		t.Helper()
		for _, c := range all {
			got := coretest.Slash(t, b.Bot, calls, by, c)
			if strings.Contains(got, "Something went wrong") {
				t.Errorf("/%s by %s crashed", c, who)
			}
			refused := strings.Contains(got, "⛔ Only")
			if refused == slices.Contains(allowed, c) {
				t.Errorf("/%s by %s: refused = %v", c, who, refused)
			}
			if refused && strings.Count(got, "\n") > 0 {
				t.Errorf("/%s by %s did something:\n%s", c, who, got)
			}
		}
	}
	check("the owner", coretest.Owner, all...)
	check("a moderator", coretest.Moderator, append(slices.Clone(everyone), moderators...)...)
	check("a member", coretest.Member, everyone...)

	help := func(by snowflake.ID, sees, not string) {
		t.Helper()
		if got := coretest.Slash(t, b.Bot, calls, by, "help"); !strings.Contains(got, sees) || strings.Contains(got, not) {
			t.Errorf("/help: no %q, or %q, in\n%s", sees, not, got)
		}
	}
	help(coretest.Owner, "/staff add", "nothing")
	help(coretest.Moderator, "/mod kick", "Owner only")
	help(coretest.Member, "Everyone", "Moderators")

	// losing the role ends it at once
	coretest.AddMember(b.Bot, coretest.Moderator, "mona")
	check("a former moderator", coretest.Moderator, everyone...)

	// so does taking the role off the list; without any roles, only the owner may
	coretest.AddMember(b.Bot, coretest.Moderator, "mona", coretest.ModRole)
	coretest.Slash(t, b.Bot, calls, coretest.Owner, "staff remove", "role", coretest.RoleID(coretest.ModRole))
	check("someone whose role isn't chosen", coretest.Moderator, everyone...)

	// a role chosen in another server doesn't count here
	b.DB.UpdateSettings(coretest.Other, func(s *storage.GuildSettings) { s.ModRoles = []snowflake.ID{coretest.ModRole} })
	check("a moderator of another server", coretest.Moderator, everyone...)
}
