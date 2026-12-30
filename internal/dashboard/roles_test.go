package dashboard

import (
	"reflect"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"potatobot/internal/api"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

// Level rewards, the welcome and the pick-your-own roles are set up here. That
// only the owner can is tested for every op in staff_test.go.
func TestRolesOnTheDashboard(t *testing.T) {
	plain, calls := coretest.Discord(t)
	b := newApp(plain)
	coretest.RaiseBot(plain)
	coretest.AddRole(plain, coretest.Guild, "@everyone", 0, discord.PermissionViewChannel|discord.PermissionSendMessages|discord.PermissionEmbedLinks)
	const good, bad, here = "700000000000000001", "700000000000000002", "300000000000000001"
	coretest.AddRole(plain, 700000000000000001, "Level_5", 1, 0)
	coretest.AddRole(plain, 700000000000000002, "Admins", 2, discord.PermissionAdministrator)
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) { s.LogChannel = coretest.Channel })
	do := func(op string, r api.Request) (any, string) {
		r.Guild = "100000000000000001"
		d, err := ask(b, api.Envelope{Op: op, User: "200000000000000002", Owner: true, Request: r})
		b.Logging.Wait()
		if err != nil {
			return nil, err.Error()
		}
		return d, ""
	}
	for _, c := range []struct {
		op     string
		r      api.Request
		logged string
	}{
		{"reward", api.Request{Entry: good, Level: 5}, "Level reward"},
		{"welcome", api.Request{Action: "message", On: true, Channel: here, Text: "Hi {user}"}, "Welcome message changed"},
		{"welcome", api.Request{Action: "role", Entry: good}, "New members get the role"},
		{"rolemenu", api.Request{Action: "save", Channel: here, Text: "Pick", Roles: []string{good}}, "Pick-your-own roles changed"},
	} {
		calls()
		risky := c.r
		if risky.Entry = bad; c.op == "rolemenu" {
			risky.Roles = []string{good, bad}
		}
		if _, err := do(c.op, risky); risky.Action != "message" && !strings.Contains(err, "Administrator") {
			t.Errorf("%s with a risky role: %q", c.op, err)
		}
		calls()
		if _, err := do(c.op, c.r); err != "" {
			t.Errorf("%s: %s", c.op, err)
		}
		if got := strings.Join(calls(), "\n"); !strings.Contains(got, c.logged) || !strings.Contains(got, "boss (`200000000000000002`)") {
			t.Errorf("%s isn't in the moderation log:\n%s", c.op, got)
		}
	}
	d, _ := do("server", api.Request{})
	s := d.(api.Server)
	if !reflect.DeepEqual(s.Rewards, []api.Reward{{Role: good, Level: 5}}) || *s.Greeting != (api.Greeting{On: true, Channel: here, Text: "Hi {user}"}) || s.NewRole != good ||
		!reflect.DeepEqual(*s.RoleMenu, api.RoleMenu{Channel: here, Text: "Pick", Roles: []string{good}}) || len(s.WelcomeProblems)+len(s.MenuProblems) != 0 {
		t.Errorf("%+v", s)
	}
	if s.Roles[0].Refused == "" || s.Roles[1].Refused == "" || s.Roles[2].Refused != "" { // potato, Admins, Level_5
		t.Errorf("roles: %+v", s.Roles)
	}
	coretest.AddRole(plain, 700000000000000001, "Level_5", 1, discord.PermissionKickMembers)
	d, _ = do("server", api.Request{})
	const why = "I can't give people Level_5: it has the right Kick Members."
	if s = d.(api.Server); s.Rewards[0].Problem != why || len(s.WelcomeProblems) != 1 || s.WelcomeProblems[0] != why || len(s.MenuProblems) != 1 {
		t.Errorf("warnings: %+v", s)
	}
	for _, r := range []api.Request{{Entry: good, Level: -1}, {Entry: good, Level: 1_000_001}} {
		if _, err := do("reward", r); !strings.Contains(err, "between") {
			t.Errorf("level %d: %q", r.Level, err)
		}
	}
	for _, op := range []string{"welcome", "rolemenu"} {
		if _, err := do(op, api.Request{Action: "x"}); err == "" {
			t.Errorf("%s: no error for an unknown action", op)
		}
	}
}
