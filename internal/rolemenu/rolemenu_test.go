package rolemenu

import (
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

func setUp(t *testing.T) (*RoleMenu, func() []string) {
	plain, calls := coretest.Discord(t)
	b := New(plain)
	plain.Use(b.Feature())
	coretest.RaiseBot(plain)
	coretest.AddRole(plain, coretest.Guild, "@everyone", 0, discord.PermissionViewChannel|discord.PermissionSendMessages)
	for i := range snowflake.ID(27) {
		coretest.AddRole(plain, base+i, "Role "+i.String(), 1, 0)
	}
	return b, calls
}

const (
	base  = 700000000000000000
	alice = "/guilds/100000000000000001/members/200000000000000003/roles/"
	here  = "/channels/300000000000000001/messages"
)

var boss = core.Actor{Owner: true}

// The button only says which role; the server's list decides.
func TestRoleButtons(t *testing.T) {
	b, calls := setUp(t)
	who := discord.Member{User: discord.User{ID: coretest.Member, Username: "alice"}}
	click := func(guild snowflake.ID, button string) string {
		return coretest.Click(t, b.Bot, calls, guild, who, button)
	}
	refused := func(what, got, why string) {
		t.Helper()
		if strings.Contains(got, "/roles/") || !strings.Contains(got, why) || !strings.Contains(got, `ANSWER 5 {"flags":64}`) {
			t.Errorf("%s: %s", what, got)
		}
	}
	refused("without a menu", click(coretest.Guild, "pick:700000000000000001"), "can't be picked anymore")
	if _, err := b.SetMenu(coretest.Guild, boss, coretest.Channel, "Pick", []snowflake.ID{700000000000000001, 700000000000000002}); err != nil {
		t.Fatal(err)
	}
	if got := click(coretest.Guild, "pick:700000000000000001"); !strings.Contains(got, "PUT "+alice+"700000000000000001") || !strings.Contains(got, `ANSWER 5 {"flags":64}`) || !strings.Contains(got, "01\\u003e now") {
		t.Errorf("giving: %s", got)
	}
	// a double click, before Discord has told anyone about the first one
	if got := click(coretest.Guild, "pick:700000000000000001"); !strings.Contains(got, "PUT "+alice+"700000000000000001") || strings.Contains(got, "❌") {
		t.Errorf("a double click: %s", got)
	}
	who.RoleIDs = []snowflake.ID{700000000000000001}
	if got := click(coretest.Guild, "pick:700000000000000001"); !strings.Contains(got, "DELETE "+alice+"700000000000000001") || !strings.Contains(got, "anymore") {
		t.Errorf("taking away: %s", got)
	}
	refused("not on the list", click(coretest.Guild, "pick:700000000000000003"), "can't be picked anymore")
	refused("nonsense", click(coretest.Guild, "pick:x"), "can't be picked anymore")
	refused("the button of another server", click(coretest.Other, "pick:700000000000000001"), "can't be picked anymore")
	if got := click(coretest.Guild, "lb:0:1"); got != "" {
		t.Errorf("not our button: %s", got)
	}
	who.Pending = true
	refused("before the rules", click(coretest.Guild, "pick:700000000000000002"), "rules first")
	who.Pending = false

	// it became risky after it was chosen
	coretest.AddRole(b.Bot, 700000000000000002, "Role 2", 1, discord.PermissionManageMessages)
	refused("a risky role", click(coretest.Guild, "pick:700000000000000002"), "can't change that role")
	coretest.AddRole(b.Bot, 700000000000000001, "Role 1", 1, discord.PermissionManageMessages)
	refused("taking a risky role away", click(coretest.Guild, "pick:700000000000000001"), "can't change that role")
	if p := b.MenuProblems(coretest.Guild); len(p) != 2 {
		t.Errorf("problems: %v", p)
	}

	// taken off the list, but the old message still has its button
	coretest.AddRole(b.Bot, 700000000000000001, "Role 1", 1, 0)
	b.DB.UpdateSettings(coretest.Guild, func(s *storage.GuildSettings) {
		s.RoleMenu = &storage.RoleMenu{Roles: []snowflake.ID{700000000000000004}}
	})
	refused("a removed role", click(coretest.Guild, "pick:700000000000000001"), "can't be picked anymore")
}

func TestSettingUpTheMenu(t *testing.T) {
	b, calls := setUp(t)
	coretest.AddChannel(t, b.Bot, coretest.Guild, 5, "roles", "")
	many := func(n int) (out []snowflake.ID) {
		for i := range n {
			out = append(out, base+snowflake.ID(i))
		}
		return out
	}
	do := func(want string, text string, err error) string {
		t.Helper()
		if err != nil {
			text = err.Error()
		}
		if !strings.Contains(text, want) {
			t.Errorf("no %q in %q", want, text)
		}
		b.Logging.Wait()
		return strings.Join(calls(), "\n")
	}
	save := func(want string, channel snowflake.ID, text string, roles []snowflake.ID) string {
		t.Helper()
		answer, err := b.SetMenu(coretest.Guild, boss, channel, text, roles)
		return do(want, answer, err)
	}
	remove := func(want string) string {
		t.Helper()
		text, err := b.RemoveMenu(coretest.Guild, boss)
		return do(want, text, err)
	}
	coretest.AddRole(b.Bot, 700000000000000026, "Mods", 1, discord.PermissionBanMembers)
	for want, got := range map[string]string{
		"nothing":    save("Write a short text", coretest.Channel, " ", many(1)),
		"long":       save("at most 1000", coretest.Channel, strings.Repeat("x", 1001), many(1)),
		"no role":    save("at least one", coretest.Channel, "x", nil),
		"26":         save("at most 25", coretest.Channel, "x", many(26)),
		"twice":      save("only be there once", coretest.Channel, "x", []snowflake.ID{700000000000000001, 700000000000000001}),
		"risky":      save("Ban Members", coretest.Channel, "x", []snowflake.ID{700000000000000001, 700000000000000026}),
		"far":        save("isn't in this server", coretest.FarChannel, "x", many(1)),
		"no channel": save("isn't in this server", 0, "x", many(1)),
		"no menu":    remove("no message to remove"),
	} {
		if got != "" {
			t.Errorf("%s: %s", want, got)
		}
	}

	got := save("can pick their roles", coretest.Channel, "Pick @everyone", many(25))
	if !strings.HasPrefix(got, "POST "+here) || strings.Count(got, `"custom_id":"pick:7000000000000000`) != 25 || strings.Count(got, `{"type":1,`) != 5 || !strings.Contains(got, `"allowed_mentions":{"parse":null,"roles":null,"users":null`) {
		t.Errorf("posting: %s", got)
	}
	if _, err := b.SetStaff(coretest.Guild, boss, "add", 700000000000000001); err == nil || !strings.Contains(err.Error(), "the pick-your-own roles") {
		t.Errorf("a picked role becomes a moderator role: %v", err)
	}
	if got := save("can pick", coretest.Channel, "New text", many(2)); !strings.HasPrefix(got, "PATCH "+here+"/400000000000000001") || strings.Contains(got, "POST") {
		t.Errorf("changing: %s", got)
	}
	if got := save("can pick", 5, "New text", many(2)); !strings.HasPrefix(got, "POST /channels/5/messages") || !strings.Contains(got, "DELETE "+here+"/400000000000000001") {
		t.Errorf("another channel: %s", got)
	}

	// deleted on Discord: posted again, and removing it is no error
	gone := func(code string) {
		coretest.Answer(b.Bot, func(call string) (int, string) {
			if strings.HasPrefix(call, "PATCH") || strings.HasPrefix(call, "DELETE") {
				return 404, `{"code":` + code + `,"message":"gone"}`
			}
			return 0, ""
		})
	}
	gone("10008")
	if got := save("can pick", 5, "Again", many(2)); !strings.HasPrefix(got, "POST /channels/5/messages") {
		t.Errorf("posting again: %s", got)
	}
	gone("10003")
	b.Client.Caches.RemoveChannel(5)
	if p := b.MenuProblems(coretest.Guild); len(p) != 1 || !strings.Contains(p[0], "deleted") {
		t.Errorf("problems: %v", p)
	}
	if got := save("can pick", coretest.Channel, "Again", many(2)); !strings.HasPrefix(got, "POST "+here) {
		t.Errorf("after the channel was deleted: %s", got)
	}
	remove("The message is gone")
	if b.DB.Settings(coretest.Guild).RoleMenu != nil {
		t.Error("still there")
	}

	// when Discord says no, nothing changes
	coretest.Answer(b.Bot, func(string) (int, string) { return 403, `{"code":50013,"message":"no"}` })
	save("didn't let me post", coretest.Channel, "x", many(1))
	if b.DB.Settings(coretest.Guild).RoleMenu != nil {
		t.Error("saved a message that isn't there")
	}
}
