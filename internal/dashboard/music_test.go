package dashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/bot/handlers"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"

	"potatobot/internal/api"
	"potatobot/internal/config"
	"potatobot/internal/coretest"
	"potatobot/internal/music"
)

const rick = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

func addVoiceChannels(t *testing.T, b *Dashboard) {
	for id, kind := range map[string]string{"300000000000000011": "2", "300000000000000012": "13"} { // voice, stage
		var ch discord.UnmarshalChannel
		if err := ch.UnmarshalJSON([]byte(`{"id":"` + id + `","guild_id":"100000000000000001","type":` + kind + `,"name":"v` + kind + `","position":` + kind + `}`)); err != nil {
			t.Fatal(err)
		}
		b.Client.Caches.AddChannel(ch.Channel.(discord.GuildChannel))
	}
}

// What a member's music page gets.
func TestMusicPage(t *testing.T) {
	b := fakeApp(t, map[string][]*music.TrackInfo{
		"ytsearch6:x": {music.FakeTrack("Song", "X", rick)},
		"ytsearch1:x": {music.FakeTrack("Song", "X", rick)},
	})
	addVoiceChannels(t, b)
	const track = `{"title":"Song","artist":"X","song":"Song","by":"X","url":"https://www.youtube.com/watch?v=dQw4w9WgXcQ","match_url":"","cover":"","platform":"YouTube","duration":null,"requested_by":"","blocked":false}`
	for _, c := range []struct {
		op   string
		r    api.Request
		want string // starts with; "!" = refused
	}{
		{"servers", api.Request{}, `[{"id":"100000000000000001","name":"Server 1","note":""`},
		{"music", api.Request{}, `{"channel":"general","yours":false,"channels":[{"id":"300000000000000011","name":"v2","listeners":0},{"id":"300000000000000012","name":"v13","listeners":0}],"current":null,"queue":[],"volume":100,"paused":false,"position":0}`},
		{"search", api.Request{Text: " "}, `[]`},
		{"search", api.Request{Text: strings.Repeat("x", 201)}, `[]`},
		{"search", api.Request{Text: "y"}, `!not found: ytsearch6:y`},
		{"search", api.Request{Text: "x"}, `[` + track + `]`},
		{"play", api.Request{Text: strings.Repeat("x", 501)}, `!enter a song`},
		{"play", api.Request{Text: "x", Channel: "300000000000000001"}, `!that voice channel doesn't exist`},
		{"play", api.Request{Text: "x", Channel: "abc"}, `!that voice channel doesn't exist`},
		{"player", api.Request{Action: "skip"}, `!nothing is playing`},
		{"play", api.Request{Text: "x"}, `{"text":"▶️ Playing Song","after":null}`},
		{"servers", api.Request{}, `[{"id":"100000000000000001","name":"Server 1","note":"Song"`},
		{"player", api.Request{Action: "pause"}, `{"text":"⏸️ Paused."`},
		{"servers", api.Request{}, `[{"id":"100000000000000001","name":"Server 1","note":"Paused: Song"`},
		{"player", api.Request{Action: "resume"}, `{"text":"▶️ Resumed."`},
		{"player", api.Request{Action: "shuffle"}, `!not enough songs in the queue to shuffle`},
		{"player", api.Request{Action: "remove", Amount: 3}, `!there's no song #3 in the queue`},
		{"player", api.Request{Action: "volume"}, `{"text":"🔊 Volume set to 0%.`},
		{"player", api.Request{Action: "volume", Amount: 100}, `{"text":"🔊 Volume set to 100% —`},
		{"player", api.Request{Action: "stop"}, `{"text":"⏹️ Stopped the music and cleared the queue."`},
		{"player", api.Request{Action: "leave"}, `{"text":"👋 Left the voice channel."`},
		{"player", api.Request{Action: "ban"}, `!unknown action`},
	} {
		c.r.Guild = "100000000000000001"
		d, err := asMember(b, c.op, c.r)
		raw, _ := json.Marshal(d)
		got := string(raw)
		if err != nil {
			got = "!" + err.Error()
		}
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s %+v: %s", c.op, c.r, got)
		}
	}
}

// A member can only control music, and only in servers they're in.
func TestMembersCanOnlyControlTheirMusic(t *testing.T) {
	b := fakeApp(t, map[string][]*music.TrackInfo{"ytsearch6:x": {music.FakeTrack("Bad", "X", rick), music.FakeTrack("Good", "X", "https://youtu.be/aaaaaaaaaaa")}})
	if _, err := b.BlacklistSong(coretest.Guild, music.BlacklistRequest{Match: "title", Title: "Bad", Reason: "private note"}); err != nil {
		t.Fatal(err)
	}
	b.Client.Caches.RemoveMember(coretest.Other, coretest.Member)
	guild := api.Request{Guild: "100000000000000001", User: "200000000000000003", Action: "add"}
	d, err := asMember(b, "search", api.Request{Guild: guild.Guild, Text: "x"})
	if j, _ := json.Marshal(d); err != nil || strings.Count(string(j), `"blocked":true`) != 1 || strings.Contains(string(j), "private note") {
		t.Errorf("search: %s %v", j, err)
	}
	if _, err := asMember(b, "play", api.Request{Guild: guild.Guild, Text: "bad"}); err == nil || !strings.Contains(err.Error(), "🚫 This song has been blacklisted on this server.") {
		t.Errorf("play: %v", err)
	}
	for name, op := range api.Ops {
		if !op.Bot {
			if name != "presence" { // the bot has its own, for the launcher
				if _, err := asOwner(b, name, guild); err == nil {
					t.Errorf("the bot answers %s", name)
				}
			}
			continue
		}
		if op.Access > api.Member {
			if _, err := asMember(b, name, guild); err == nil || !strings.Contains(err.Error(), "owner") {
				t.Errorf("a member may use %s: %v", name, err)
			}
			continue
		}
		if name == "servers" {
			d, _ := asMember(b, name, api.Request{})
			if l := d.([]api.Named); len(l) != 1 || l[0].ID != guild.Guild {
				t.Errorf("servers: %+v", l)
			}
			continue
		}
		other := api.Request{Guild: "100000000000000002", Action: "skip", Text: "x"}
		if _, err := asMember(b, name, other); err == nil || !strings.Contains(err.Error(), "or you aren't") {
			t.Errorf("%s in another server: %v", name, err)
		}
		for _, user := range []string{"", "0", "200000000000000099"} { // nobody, or a stranger
			if _, err := b.safeControl(api.Envelope{Op: name, User: user, Request: guild}); err == nil || !strings.Contains(err.Error(), "or you aren't") {
				t.Errorf("%s by %q: %v", name, user, err)
			}
		}
	}
	b.Client.Caches.RemoveMember(coretest.Guild, coretest.Member) // kicked
	if _, err := asMember(b, "music", guild); err == nil {
		t.Error("someone who left can go on")
	}
	b.Cfg.Features = map[string]bool{"music": false}
	if _, err := asOwner(b, "music", guild); err == nil || !strings.Contains(err.Error(), "switched off") {
		t.Errorf("switched off: %v", err)
	}
}

// Whoever leaves a server, or is kicked or banned, can't do anything there from
// that moment on, although they're still logged in. Every op, after Discord's
// own message that they left.
func TestLeavingEndsAccess(t *testing.T) {
	b := fakeApp(t, map[string][]*music.TrackInfo{"ytsearch6:x": {music.FakeTrack("Song", "X", rick)}, "ytsearch1:x": {music.FakeTrack("Song", "X", rick)}})
	here := discord.Member{GuildID: coretest.Guild, User: discord.User{ID: coretest.Member, Username: "alice"}}
	b.Client.Caches.AddMember(discord.Member{GuildID: coretest.Other, User: here.User})
	b.Client.EventManager = bot.NewEventManager(b.Client)
	event := func(kind gateway.EventType, data gateway.EventData) {
		handlers.GetGatewayHandlers()[kind].HandleGatewayEvent(b.Client, 0, 0, data)
	}
	try := func(when string, allowed bool) {
		t.Helper()
		for name, op := range api.Ops {
			if !op.Bot || op.Access != api.Member {
				continue
			}
			d, err := asMember(b, name, api.Request{Guild: "100000000000000001", Action: "volume", Amount: 100, Text: "x"})
			if name == "servers" {
				if raw, _ := json.Marshal(d); strings.Contains(string(raw), "100000000000000001") != allowed || !strings.Contains(string(raw), "100000000000000002") {
					t.Errorf("%s, servers: %s", when, raw)
				}
			} else if refused := err != nil && strings.Contains(err.Error(), "or you aren't"); refused == allowed {
				t.Errorf("%s, %s: %v", when, name, err)
			}
		}
	}
	try("a member", true)
	event(gateway.EventTypeGuildMemberRemove, gateway.EventGuildMemberRemove{GuildID: coretest.Guild, User: here.User})
	try("after leaving", false)
	event(gateway.EventTypeGuildMemberAdd, gateway.EventGuildMemberAdd{Member: here})
	try("back again", true)
}

// A part that's switched off can't be used from the dashboard either.
func TestSwitchedOff(t *testing.T) {
	b := fakeApp(t, nil)
	r := api.Request{Guild: "100000000000000001", User: "200000000000000003"}
	for _, s := range config.Switches {
		b.Cfg.Features = map[string]bool{s.Name: false}
		for name, op := range api.Ops {
			if op.Bot && op.Part == s.Name {
				if _, err := asOwner(b, name, r); err == nil || !strings.Contains(err.Error(), "switched off") {
					t.Errorf("%s without %s: %v", name, s.Name, err)
				}
			}
			if s.Name == "dashboard" && op.Bot && op.Access == api.Member {
				if _, err := asMember(b, name, r); err == nil || !strings.Contains(err.Error(), "switched off") {
					t.Errorf("a member can still use %s: %v", name, err)
				}
			}
		}
	}
	if _, err := asOwner(b, "server", r); err != nil {
		t.Errorf("the owner needs their dashboard: %v", err)
	}
}

// Members don't learn about voice channels they can't join, and can't send the
// bot there.
func TestHiddenVoiceChannels(t *testing.T) {
	b := fakeApp(t, map[string][]*music.TrackInfo{"ytsearch1:x": {music.FakeTrack("Song", "X", rick)}})
	addVoiceChannels(t, b)
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionViewChannel | discord.PermissionConnect | discord.PermissionSpeak})
	var staff discord.UnmarshalChannel // where the bot is now
	if err := staff.UnmarshalJSON([]byte(`{"id":"300000000000000001","guild_id":"100000000000000001","type":2,"name":"staff room",
		"permission_overwrites":[{"id":"100000000000000001","type":0,"allow":"0","deny":"1024"},{"id":"200000000000000001","type":1,"allow":"1024","deny":"0"}]}`)); err != nil {
		t.Fatal(err)
	}
	b.Client.Caches.AddChannel(staff.Channel.(discord.GuildChannel))
	r := api.Request{Guild: "100000000000000001", Text: "x"}
	if d, _ := asOwner(b, "music", r); !strings.Contains(fmt.Sprint(d), "staff room") || len(d.(api.Player).Channels) != 3 {
		t.Errorf("the owner sees %+v", d)
	}
	d, err := asMember(b, "music", r)
	if err != nil || strings.Contains(fmt.Sprint(d), "staff room") || len(d.(api.Player).Channels) != 2 || d.(api.Player).Channel == "" {
		t.Errorf("a member sees %+v %v", d, err)
	}
	r.Channel = "300000000000000001"
	if _, err := asMember(b, "play", r); err == nil || !strings.Contains(err.Error(), "that voice channel doesn't exist") {
		t.Errorf("playing in a hidden channel: %v", err)
	}
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionViewChannel | discord.PermissionSpeak})
	r.Channel = "300000000000000011"
	if _, err := asMember(b, "play", r); err == nil || !strings.Contains(err.Error(), "that voice channel doesn't exist") {
		t.Errorf("playing in a channel they see but can't join: %v", err)
	}
	b.Client.Caches.AddRole(discord.Role{ID: coretest.Guild, GuildID: coretest.Guild, Permissions: discord.PermissionViewChannel | discord.PermissionConnect | discord.PermissionSpeak})
	r.Channel = "" // where the bot is
	if _, err := asMember(b, "play", r); err != nil {
		t.Fatal(err)
	}
	r.Channel = "300000000000000011"
	if _, err := asMember(b, "play", r); err == nil || !strings.Contains(err.Error(), "already playing") || strings.Contains(err.Error(), "staff") {
		t.Errorf("playing elsewhere: %v", err)
	}
}

// Someone who types quickly only waits for their newest search.
func TestNewerSearchReplacesOlder(t *testing.T) {
	b := fakeApp(t, nil)
	stopped := false
	b.searches["200000000000000003"] = func() { stopped = true }
	_, _ = asMember(b, "search", api.Request{Guild: "100000000000000001", Text: "x"})
	if !stopped || len(b.searches) != 0 {
		t.Errorf("%v %v", stopped, b.searches)
	}
}

// /panel tells the launcher about the code in the link.
func TestLoginLine(t *testing.T) {
	b := fakeApp(t, nil)
	var out bytes.Buffer
	b.ServeControl(strings.NewReader(""), &out, func() bool { return true })
	b.send(api.Answer{Login: &api.Login{Code: "abc", User: "1"}})
	if out.String() != `{"login":{"code":"abc","user":"1","name":"","guild":""}}`+"\n" {
		t.Errorf("%s", out.String())
	}
}

func TestControlBlacklist(t *testing.T) {
	b := fakeApp(t, map[string][]*music.TrackInfo{
		"https://youtu.be/aaaaaaaaaaa": {music.FakeTrack("Artist - Song (Official Video)", "Artist", "https://youtu.be/aaaaaaaaaaa")},
		"ytsearch5:Adele - Hello":      {music.FakeTrack("Hello", "Adele", rick)}, rick: {music.FakeTrack("Hello", "Adele", rick)},
	})
	do := func(op string, r api.Request, out any) error {
		if r.Guild == "" {
			r.Guild = "100000000000000001"
		}
		d, err := asOwner(b, op, r)
		j, _ := json.Marshal(d)
		if out != nil {
			_ = json.Unmarshal(j, out)
		}
		return err
	}
	for _, link := range []string{"https://youtu.be/aaaaaaaaaaa", "https://open.spotify.com/track/one"} {
		if _, err := b.Play(coretest.Guild, coretest.Member, "alice", 0, coretest.Channel, link); err != nil {
			t.Fatal(err)
		}
	}
	var m api.Player
	for end := time.Now().Add(3 * time.Second); (len(m.Queue) == 0 || m.Queue[0].MatchURL == "") && time.Now().Before(end); time.Sleep(time.Millisecond) {
		m = api.Player{}
		if err := do("music", api.Request{}, &m); err != nil {
			t.Fatal(err)
		}
	}
	if m.Channel != "general" || m.Current.Song != "Song" || m.Current.By != "Artist" ||
		len(m.Queue) != 1 || m.Queue[0].Platform != "Spotify" || m.Queue[0].MatchURL != rick {
		t.Fatalf("%+v", m)
	}
	q := m.Queue[0]
	var res struct{ Text string }
	if err := do("blacklist", api.Request{Action: "add", Match: "link", Link: q.URL, MatchURL: q.MatchURL, Title: q.Title, Artist: q.Artist}, &res); err != nil ||
		!strings.Contains(res.Text, "Removed 1") {
		t.Errorf("%v %s", err, res.Text)
	}
	m = api.Player{}
	if _ = do("music", api.Request{}, &m); len(m.Queue) != 0 || m.Current.Song != "Song" {
		t.Errorf("queue: %+v", m)
	}
	var list, other []api.Blocked
	_ = do("blacklist", api.Request{Action: "list"}, &list)
	_ = do("blacklist", api.Request{Action: "list", Guild: "100000000000000002"}, &other)
	if len(list) != 1 || len(other) != 0 {
		t.Fatalf("%+v %+v", list, other)
	}
	if do("blacklist", api.Request{Action: "remove", Entry: list[0].ID, Guild: "100000000000000002"}, nil) == nil {
		t.Error("removed through another server")
	}
	if err := do("blacklist", api.Request{Action: "remove", Entry: list[0].ID}, nil); err != nil || len(b.BlacklistEntries(coretest.Guild)) != 0 {
		t.Error("not removed")
	}
	if do("blacklist", api.Request{Action: "remove", Entry: list[0].ID}, nil) == nil {
		t.Error("removed twice")
	}
}
