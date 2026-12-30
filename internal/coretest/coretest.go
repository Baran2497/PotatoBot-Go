// Package coretest is a pretend Discord for the tests of every feature.
package coretest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/config"
	"potatobot/internal/core"
	"potatobot/internal/storage"
)

const (
	Guild      = 100000000000000001
	Other      = 100000000000000002
	Bot        = 200000000000000001
	Owner      = 200000000000000002
	Member     = 200000000000000003
	Moderator  = 200000000000000004 // only after AddModerator
	ServerBoss = 200000000000000005 // the servers' owner on Discord; not a member until a test adds them
	ModRole    = 600000000000000001
	Channel    = 300000000000000001
	FarChannel = 300000000000000002 // a channel in the other server
	DM         = 300000000000000009 // everyone's private messages
)

func NewDB(t testing.TB) *storage.DB {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// fakeDiscord is a bot whose requests go to a local server that records them.
func Discord(t *testing.T) (*core.Bot, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	c := cache.New(cache.WithCaches(cache.FlagsAll))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/bans"):
			fmt.Fprint(w, `[{"reason":"spam","user":{"id":"200000000000000009","username":"banned"}}]`)
		case strings.Contains(r.URL.Path, "/members/") && r.Method != "DELETE":
			m, ok := c.Member(Guild, id(r))
			if !ok {
				m.User = discord.User{ID: id(r), Username: "alice"}
			}
			j, _ := json.Marshal(map[string]any{"user": m.User, "roles": append([]snowflake.ID{}, m.RoleIDs...)})
			_, _ = w.Write(j)
		case strings.HasPrefix(r.URL.Path, "/guilds/") && strings.Count(r.URL.Path, "/") == 2:
			g, _ := c.Guild(id(r))
			j, _ := json.Marshal(discord.RestGuild{Guild: g.Guild, Roles: slices.Collect(c.Roles(g.ID))})
			_, _ = w.Write(j)
		case r.URL.Path == "/users/@me/channels":
			fmt.Fprintf(w, `{"id":"%d","type":1}`, DM)
		case strings.HasPrefix(r.URL.Path, "/users/"):
			fmt.Fprintf(w, `{"id":"%d","username":"looked_up"}`, id(r))
		case strings.HasSuffix(r.URL.Path, "/members"):
			fmt.Fprint(w, `[{"user":{"id":"200000000000000003","username":"alice"}},{"user":{"id":"200000000000000001","username":"potato","bot":true}}]`)
		case strings.HasSuffix(r.URL.Path, "/webhooks") && r.Method == "POST":
			fmt.Fprint(w, `{"id":"500000000000000001","type":1,"token":"hook","channel_id":"300000000000000001"}`)
		case strings.Contains(r.URL.Path, "/roles/"):
			fmt.Fprint(w, `{"id":"100000000000000001","name":"@everyone","permissions":"0"}`)
		case strings.HasSuffix(r.URL.Path, "/messages") && r.Method == "GET": // two new ones and one from 2015
			now := snowflake.New(time.Now())
			fmt.Fprintf(w, `[{"id":"%d"},{"id":"%d"},{"id":"100000000000000000"}]`, now, now-1)
		case strings.HasSuffix(r.URL.Path, "/messages"):
			fmt.Fprint(w, `{"id":"400000000000000001","channel_id":"300000000000000001"}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	b := core.New(&config.Config{OwnerID: "200000000000000002", Brand: config.Brand{Name: "PotatoBot", Emoji: "🥔", Fact: "Cam Loves Candy"}}, NewDB(t))
	t.Cleanup(b.Logging.Wait)
	b.Client = &bot.Client{
		Caches:  c,
		Rest:    rest.New(rest.NewClient("x", rest.WithURL(srv.URL))),
		Gateway: gateway.New("x", func(gateway.Gateway, gateway.EventType, int, gateway.EventData) {}), // never connected
	}
	c.SetSelfUser(discord.OAuth2User{User: discord.User{ID: Bot, Username: "potato", Bot: true}})
	for _, g := range []snowflake.ID{Guild, Other} {
		c.AddGuild(discord.CacheGuild{Guild: discord.Guild{ID: g, Name: "Server " + g.String()[17:], OwnerID: ServerBoss}})
		c.AddRole(discord.Role{ID: g, GuildID: g, Permissions: discord.PermissionSendMessages | discord.PermissionManageRoles | discord.PermissionManageChannels})
	}
	for id, name := range map[snowflake.ID]string{Bot: "potato", Owner: "boss", Member: "alice"} {
		c.AddMember(discord.Member{GuildID: Guild, User: discord.User{ID: id, Username: name, Bot: id == Bot}})
	}
	AddChannel(t, b, Guild, Channel, "general", "")
	AddChannel(t, b, Other, FarChannel, "general", "")
	return b, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := calls
		calls = nil
		return out
	}
}

func id(r *http.Request) snowflake.ID { return snowflake.MustParse(filepath.Base(r.URL.Path)) }

// AddChannel adds a text channel. overwrites is JSON like Discord's, without the [].
func AddChannel(t *testing.T, b *core.Bot, guild, id snowflake.ID, name, overwrites string) {
	t.Helper()
	var ch discord.GuildTextChannel
	if err := json.Unmarshal(fmt.Appendf(nil, `{"id":"%d","guild_id":"%d","type":0,"name":"%s","permission_overwrites":[%s]}`, id, guild, name, overwrites), &ch); err != nil {
		t.Fatal(err)
	}
	b.Client.Caches.AddChannel(ch)
}

// AddMember adds someone to the first server, or changes which roles they have.
func AddMember(b *core.Bot, id snowflake.ID, name string, roles ...snowflake.ID) {
	b.Client.Caches.AddMember(discord.Member{GuildID: Guild, User: discord.User{ID: id, Username: name}, RoleIDs: roles})
}

// AddModerator adds "mona", with the role ModRole at position 5, which can see
// every channel and is chosen as a moderator role.
func AddModerator(b *core.Bot) {
	b.Client.Caches.AddRole(discord.Role{ID: ModRole, GuildID: Guild, Name: "Mods", Position: 5, Permissions: discord.PermissionViewChannel})
	AddMember(b, Moderator, "mona", ModRole)
	b.DB.UpdateSettings(Guild, func(s *storage.GuildSettings) { s.ModRoles = []snowflake.ID{ModRole} })
}

// AddRole adds a role to the first server.
func AddRole(b *core.Bot, id snowflake.ID, name string, position int, rights discord.Permissions) {
	b.Client.Caches.AddRole(discord.Role{ID: id, GuildID: Guild, Name: name, Position: position, Permissions: rights})
}

// RaiseBot gives the bot a role at position 10, so it can give people the ones below.
func RaiseBot(b *core.Bot) {
	const id = 600000000000000010
	AddRole(b, id, "potato", 10, discord.PermissionManageRoles)
	b.Client.Caches.AddMember(discord.Member{GuildID: Guild, User: discord.User{ID: Bot, Username: "potato", Bot: true}, RoleIDs: []snowflake.ID{id}})
}

// Answer lets f answer requests to Discord instead of the pretend one; status 0
// passes them on.
func Answer(b *core.Bot, f func(call string) (status int, body string)) {
	next := cmp.Or(b.Client.Rest.HTTPClient().Transport, http.DefaultTransport)
	b.Client.Rest.HTTPClient().Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		status, body := f(r.Method + " " + r.URL.Path)
		if status == 0 {
			return next.RoundTrip(r)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
