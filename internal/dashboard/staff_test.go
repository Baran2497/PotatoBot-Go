package dashboard

import (
	"slices"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/api"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

// Moderators have no more rights on the dashboard than other members.
func TestStaffOnTheDashboard(t *testing.T) {
	plain, calls := coretest.Discord(t)
	b := newApp(plain)
	coretest.AddModerator(plain)
	b.Client.Caches.AddRole(discord.Role{ID: 2, GuildID: coretest.Guild, Name: "Helpers"})
	b.Client.Caches.AddRole(discord.Role{ID: 3, GuildID: coretest.Guild, Name: "potato", Managed: true})
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionViewChannel | discord.PermissionSendMessages | discord.PermissionEmbedLinks})
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.ModRoles = append(s.ModRoles, 9) }) // deleted
	before := b.DB.Settings(coretest.Guild)
	r := api.Request{Guild: "100000000000000001", User: "200000000000000003", Channel: "300000000000000001", Entry: "600000000000000001", Text: "x"}
	for op, info := range api.Ops {
		if !info.Bot || info.Access != api.Owner {
			continue
		}
		for _, user := range []string{"200000000000000004", "200000000000000003"} {
			for _, r.Action = range []string{"add", "remove", "log", "kick", "block"} {
				if _, err := ask(b, api.Envelope{Op: op, User: user, Request: r}); err == nil || !strings.Contains(err.Error(), "only the bot's owner") {
					t.Errorf("%s %s by %s: %v", op, r.Action, user, err)
				}
			}
		}
	}
	if s := b.DB.Settings(coretest.Guild); !slices.Equal(s.ModRoles, before.ModRoles) || s.LogChannel != 0 || len(calls()) > 0 {
		t.Errorf("something changed: %+v", s)
	}

	owner := func(op string, r api.Request) any {
		t.Helper()
		r.Guild = "100000000000000001"
		d, err := ask(b, api.Envelope{Op: op, User: "200000000000000002", Owner: true, Request: r})
		if err != nil {
			t.Errorf("%s %+v: %v", op, r, err)
		}
		return d
	}
	s := owner("server", api.Request{}).(api.Server)
	for i, r := range s.Roles { // the bot has no role here, so it can't give people any
		if (r.Refused == "") != (r.Name == "a deleted role") || strings.Contains(r.Refused, "*") {
			t.Errorf("%s: %q", r.Name, r.Refused)
		}
		s.Roles[i].Refused = ""
	}
	if want := []api.Role{{ID: "600000000000000001", Name: "Mods", Mods: true}, {ID: "2", Name: "Helpers"}, {ID: "9", Name: "a deleted role", Mods: true}}; !slices.Equal(s.Roles, want) || s.Log != "" || len(s.Warnings) != 1 {
		t.Errorf("%+v", s)
	}
	owner("staff", api.Request{Action: "log", Channel: "300000000000000001"})
	owner("staff", api.Request{Action: "remove", Entry: "600000000000000001"})
	if s = owner("server", api.Request{}).(api.Server); s.Log != "300000000000000001" || len(s.Warnings) != 1 || len(s.Roles) != 2 || s.Roles[0].Mods {
		t.Errorf("%+v", s)
	}
	b.Logging.Wait()
	calls()

	// what the owner does here is logged too
	alice := snowflake.ID(coretest.Member).String()
	for want, do := range map[string]func(){
		"Kicked":           func() { owner("mod", api.Request{Action: "kick", User: alice}) },
		"Channel locked":   func() { owner("mod", api.Request{Action: "lock", Channel: "300000000000000001"}) },
		"warnings cleared": func() { owner("warnings", api.Request{User: alice}) },
		"Word blocked":     func() { owner("filter", api.Request{Action: "block", Text: "potato"}) },
		"Moderation log": func() {
			owner("staff", api.Request{Action: "log"})
			owner("staff", api.Request{Action: "log", Channel: "300000000000000001"})
		},
	} {
		do()
		b.Logging.Wait()
		if got := strings.Join(calls(), "\n"); !strings.Contains(got, want) || !strings.Contains(got, "boss (`200000000000000002`)") {
			t.Errorf("no %q by boss in the log:\n%s", want, got)
		}
	}
}
