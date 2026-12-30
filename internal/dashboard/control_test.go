package dashboard

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"potatobot/internal/api"
	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/filter"
	"potatobot/internal/moderation"
	"potatobot/internal/music"
	"potatobot/internal/ranking"
	"potatobot/internal/rolemenu"
	"potatobot/internal/storage"
	"potatobot/internal/welcome"
)

// newApp is the bot with all its features, not connected to anything.
func newApp(b *core.Bot) *Dashboard {
	return New(b, filter.New(b), ranking.New(b), moderation.New(b), music.New(b), welcome.New(b), rolemenu.New(b))
}

func asOwner(b *Dashboard, op string, r api.Request) (any, error) {
	return ask(b, api.Envelope{Op: op, Owner: true, Request: r})
}

func asMember(b *Dashboard, op string, r api.Request) (any, error) {
	return ask(b, api.Envelope{Op: op, User: "200000000000000003", Request: r})
}

// ask also checks that the answer is what the website expects.
func ask(b *Dashboard, e api.Envelope) (any, error) {
	v, err := b.safeControl(e)
	want := cmp.Or[any](api.Ops[e.Op].Answer, api.Reply{})
	if e.Op == "blacklist" && e.Request.Action == "list" {
		want = []api.Blocked{}
	}
	if api.Ops[e.Op].Bot && err == nil && reflect.TypeOf(v) != reflect.TypeOf(want) {
		return nil, fmt.Errorf("%s %s answers with %T, not %T", e.Op, e.Request.Action, v, want)
	}
	return v, err
}

// Every op the bot answers, once, so ask sees all their types.
func TestAnswerTypes(t *testing.T) {
	plain, _ := coretest.Discord(t)
	b := newApp(plain)
	r := api.Request{Guild: "100000000000000001", User: "200000000000000003", Channel: "300000000000000001"}
	actions := map[string]string{"mod": "kick", "rank": "reset", "serverrank": "registerall", "filter": "block", "blacklist": "list", "player": "stop"}
	for name, op := range api.Ops {
		r.Action, r.Text = actions[name], "word"
		if name == "bans" || name == "play" || name == "search" { // need more of a server; the compiler knows their types
			continue
		}
		if op.Bot {
			if _, err := asOwner(b, name, r); err != nil && strings.Contains(err.Error(), "answers with") {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

// fakeApp is a complete bot that plays made-up songs, see Fake.
func fakeApp(t *testing.T, lists map[string][]*music.TrackInfo) *Dashboard {
	t.Helper()
	plain, _ := coretest.Discord(t)
	plain.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionsAll})
	b := newApp(plain)
	_, stop := b.Fake(coretest.Guild, coretest.Channel, lists)
	t.Cleanup(stop)
	return b
}

func TestControlActions(t *testing.T) {
	plain, calls := coretest.Discord(t)
	b := newApp(plain)
	base := api.Request{Guild: "100000000000000001", User: "200000000000000003", Channel: "300000000000000001"}
	do := func(change func(*api.Request) string) (string, error) {
		r := base
		op := change(&r)
		d, err := asOwner(b, op, r)
		j, _ := json.Marshal(d)
		return string(j), err
	}
	for _, c := range []struct {
		op, action string
		amount     int
		want       string // the request Discord must get
	}{
		{"mod", "kick", 0, "DELETE /guilds/100000000000000001/members/200000000000000003"},
		{"mod", "ban", 0, "PUT /guilds/100000000000000001/bans/200000000000000003"},
		{"mod", "unban", 0, "DELETE /guilds/100000000000000001/bans/200000000000000003"},
		{"mod", "timeout", 10, `PATCH /guilds/100000000000000001/members/200000000000000003 {"communication_disabled_until":"20`},
		{"mod", "untimeout", 0, `PATCH /guilds/100000000000000001/members/200000000000000003 {"communication_disabled_until":null`},
		{"mod", "slowmode", 5, `PATCH /channels/300000000000000001 {"rate_limit_per_user":5`},
		{"mod", "lock", 0, "PUT /channels/300000000000000001/permissions/100000000000000001"},
		{"mod", "purge", 3, "POST /channels/300000000000000001/messages/bulk-delete"},
		{"mod", "say", 0, `POST /channels/300000000000000001/messages {"content":"hello"`},
	} {
		text, err := do(func(r *api.Request) string { r.Action, r.Amount, r.Text = c.action, c.amount, "hello"; return c.op })
		got := strings.Join(calls(), "\n")
		// the fake server answers channel edits with nothing, which only slowmode minds
		if (err != nil && c.action != "slowmode") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %s %v\nsent: %s", c.action, text, err, got)
		}
		if strings.ContainsAny(text, "*`<") {
			t.Errorf("%s: Discord formatting in %s", c.action, text)
		}
	}
	// refused before anything is sent to Discord
	for name, change := range map[string]func(*api.Request) string{
		"owner":     func(r *api.Request) string { r.Action, r.User = "ban", "200000000000000002"; return "mod" },
		"itself":    func(r *api.Request) string { r.Action, r.User = "kick", "200000000000000001"; return "mod" },
		"no member": func(r *api.Request) string { r.Action, r.User = "ban", ""; return "mod" },
		"other server": func(r *api.Request) string {
			r.Action, r.Text, r.Channel = "say", "x", "300000000000000002"
			return "mod"
		},
		"unknown server": func(r *api.Request) string { r.Guild = "100000000000000009"; return "members" },
		"long timeout":   func(r *api.Request) string { r.Action, r.Amount = "timeout", 99999; return "mod" },
		"purge 1000":     func(r *api.Request) string { r.Action, r.Amount = "purge", 1000; return "mod" },
		"level 0":        func(r *api.Request) string { r.Action, r.Level = "change", 0; return "rank" },
		"bot rank": func(r *api.Request) string {
			r.Action, r.Amount, r.User = "addxp", 5, "200000000000000001"
			return "rank"
		},
		"unknown action": func(r *api.Request) string { r.Action = "explode"; return "rank" },
	} {
		if text, err := do(change); err == nil {
			t.Errorf("%s: allowed (%s)", name, text)
		}
		if c := calls(); len(c) > 0 {
			t.Errorf("%s: sent %v", name, c)
		}
	}
}

func TestControlRanksAndLists(t *testing.T) {
	plain, _ := coretest.Discord(t)
	b := newApp(plain)
	do := func(op string, r api.Request) string {
		r.Guild = "100000000000000001"
		d, err := asOwner(b, op, r)
		if err != nil {
			t.Errorf("%s %s: %v", op, r.Action, err)
		}
		j, _ := json.Marshal(d)
		return string(j)
	}
	alice := "200000000000000003"
	do("rank", api.Request{Action: "change", User: alice, Level: 5, XP: 20})
	do("rank", api.Request{Action: "addxp", User: alice, Amount: 30})
	do("rank", api.Request{Action: "addlevels", User: alice, Amount: 2})
	do("rank", api.Request{Action: "removelevels", User: alice, Amount: 1})
	do("rank", api.Request{Action: "addxp", User: alice, Amount: 7})
	do("rank", api.Request{Action: "xpmultiplier", User: alice, Multiplier: 2.5})
	if e := b.DB.Entry(coretest.Guild, coretest.Member); e.Level != 6 || e.Points != 7 || e.XPCounter != 2.5 {
		t.Errorf("rank: %+v", e)
	}
	if s := do("members", api.Request{}); !strings.Contains(s, `"total":3`) || strings.Index(s, "alice") > strings.Index(s, "boss") {
		t.Errorf("members: %s", s)
	}
	if s := do("members", api.Request{Text: "@ALI"}); !strings.Contains(s, `"total":1`) || !strings.Contains(s, `"level":6`) {
		t.Errorf("search: %s", s)
	}
	do("filter", api.Request{Action: "block", Text: "Potato"})
	do("serverrank", api.Request{Action: "serverxp", Multiplier: 3})
	if s := do("server", api.Request{}); !strings.Contains(s, `"block":["potato"]`) || !strings.Contains(s, `"multiplier":3`) || !strings.Contains(s, "general") {
		t.Errorf("server: %s", s)
	}
	do("filter", api.Request{Action: "remove", Text: "potato"})
	if len(b.DB.Settings(coretest.Guild).FilterBlock) != 0 {
		t.Error("word not removed")
	}
	if s := do("bans", api.Request{}); !strings.Contains(s, "banned") || !strings.Contains(s, "spam") {
		t.Errorf("bans: %s", s)
	}
	do("lockdown", api.Request{On: true})
	if b.DB.Settings(coretest.Guild).Lockdown == nil {
		t.Error("lockdown not on")
	}
	do("lockdown", api.Request{})
	if b.DB.Settings(coretest.Guild).Lockdown != nil {
		t.Error("lockdown not lifted")
	}
	do("serverrank", api.Request{Action: "resetall"})
	if b.DB.Entry(coretest.Guild, coretest.Member).Level != 1 {
		t.Error("ranks not reset")
	}
}

func TestControlXP(t *testing.T) {
	plain, calls := coretest.Discord(t)
	b := newApp(plain)
	for _, g := range []uint64{coretest.Guild, coretest.Other} {
		b.DB.UpdateEntry(g, coretest.Owner, "boss", func(e *storage.Entry) { e.SetLevel(10) })
		b.DB.UpdateEntry(g, coretest.Member, "alice", func(e *storage.Entry) { e.SetLevel(2) })
	}
	do := func(r api.Request) (api.Reply, error) {
		r.Guild, r.User = "100000000000000001", "200000000000000003"
		d, err := asOwner(b, "rank", r)
		c, _ := d.(api.Reply)
		return c, err
	}
	for _, c := range []struct {
		r             api.Request
		level, points int64
		position      int
	}{
		{api.Request{Action: "addxp", Amount: 399}, 2, 399, 2},
		{api.Request{Action: "addxp", Amount: 1}, 3, 0, 2},                       // levels up
		{api.Request{Action: "removexp", Amount: 1}, 2, 399, 2},                  // and back down
		{api.Request{Action: "addlevels", Amount: 20, KeepXP: true}, 22, 399, 1}, // passes the other member
		{api.Request{Action: "removelevels", Amount: 2, KeepXP: true}, 20, 399, 1},
		{api.Request{Action: "setxp", Amount: 899}, 20, 899, 1},
		{api.Request{Action: "setlevel", Level: 3, KeepXP: true}, 3, 399, 2}, // 899 XP would be another level
		{api.Request{Action: "addlevels", Amount: 1}, 4, 0, 2},
		{api.Request{Action: "change", Level: 4, XP: 499}, 4, 499, 2},
		{api.Request{Action: "setxp", Amount: 1000}, 6, 0, 2}, // 500 for each of levels 4 and 5
		{api.Request{Action: "removelevels", Amount: 50}, 1, 0, 2},
		{api.Request{Action: "addxp", Amount: 10}, 1, 10, 2},
		{api.Request{Action: "removexp", Amount: 1000}, 1, 0, 2},
		{api.Request{Action: "setlevel", Level: 9}, 9, 0, 2},
		{api.Request{Action: "reset"}, 1, 0, 2},
	} {
		got, err := do(c.r)
		if err != nil || got.After.Level != c.level || got.After.XP != c.points || got.After.Position != c.position || got.After.Needed != storage.Needed(c.level) {
			t.Errorf("%s: %v %+v", c.r.Action, err, got)
		}
		if !strings.Contains(got.Text, "level "+core.FmtNum(c.level)+" with "+core.FmtNum(c.points)+" XP") {
			t.Errorf("%s: %+v", c.r.Action, got)
		}
		if e := b.DB.Entry(coretest.Guild, coretest.Member); e.Level != c.level || e.Points != c.points {
			t.Errorf("%s not saved: %+v", c.r.Action, e)
		}
	}
	if got, err := do(api.Request{Action: "xpmultiplier", Multiplier: 1.5}); err != nil || got.After.Multiplier != 1.5 || !strings.Contains(got.Text, "1x → XP multiplier 1.5x") {
		t.Errorf("%v %+v", err, got)
	}
	before := *b.DB.Entry(coretest.Guild, coretest.Member)
	for _, r := range []api.Request{{Action: "addxp"}, {Action: "addxp", Amount: -5}, {Action: "removexp", Amount: -5}, {Action: "setxp", Amount: -1}, {Action: "setxp", Amount: ranking.MaxPointsEdit + 1},
		{Action: "setlevel"}, {Action: "setlevel", Level: -2}, {Action: "addlevels", Amount: -1}, {Action: "change", Level: 4, XP: 500}, {Action: "change", Level: 4, XP: -1},
		{Action: "xpmultiplier", Multiplier: -1}, {Action: "xpmultiplier", Multiplier: 101}} {
		if _, err := do(r); err == nil {
			t.Errorf("allowed %+v", r)
		}
	}
	if *b.DB.Entry(coretest.Guild, coretest.Member) != before {
		t.Error("a refused edit changed something")
	}
	if e := b.DB.Entry(coretest.Other, coretest.Member); e.Level != 2 || e.Points != 0 || e.XPCounter != 1 {
		t.Errorf("another server changed: %+v", e)
	}
	if c := calls(); len(c) > 0 {
		t.Errorf("sent to Discord: %v", c)
	}
	d, err := asOwner(b, "member", api.Request{Guild: "100000000000000001", User: "200000000000000003"})
	if m, ok := d.(api.Person); err != nil || !ok || m.Rank.Position != 2 || m.Rank.Level != 1 || m.Rank.Multiplier != 1.5 {
		t.Errorf("%v %+v", err, d)
	}
}

func TestServeControl(t *testing.T) {
	plain, _ := coretest.Discord(t)
	b := newApp(plain)
	pr, pw := io.Pipe()
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(io.TeeReader(pr, &out))
		for range 2 {
			var r api.Answer
			if dec.Decode(&r) != nil {
				return
			}
			if (r.ID == 1) != (r.Error == "") {
				t.Errorf("%+v", r)
			}
		}
	}()
	b.ServeControl(strings.NewReader("{\"id\":1,\"op\":\"servers\",\"owner\":true}\nnonsense\n{\"id\":2,\"op\":\"nope\",\"owner\":true}\n"), pw, func() bool { return true })
	<-done
}

func TestControlPresence(t *testing.T) {
	t.Chdir(t.TempDir()) // the settings are in data/
	plain, calls := coretest.Discord(t)
	b := newApp(plain)
	d, err := asOwner(b, "presence", api.Request{Action: "state"}) // without a server
	if j, _ := json.Marshal(d); err != nil || !strings.Contains(string(j), `"note":"potato"`) {
		t.Errorf("%s %v", j, err)
	}
	for _, a := range []string{"next", "pause", "explode"} {
		if _, err := asOwner(b, "presence", api.Request{Action: a}); err == nil {
			t.Errorf("%s: allowed", a)
		}
	}
	if c := calls(); len(c) > 0 {
		t.Errorf("sent %v", c)
	}
}
