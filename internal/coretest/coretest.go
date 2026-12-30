// Package coretest is a pretend Discord for the tests of every feature.
package coretest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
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
	Channel    = 300000000000000001
	FarChannel = 300000000000000002 // a channel in the other server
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
			fmt.Fprintf(w, `{"user":{"id":"%s","username":"alice"},"roles":[]}`, filepath.Base(r.URL.Path))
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
	c := cache.New(cache.WithCaches(cache.FlagsAll))
	b.Client = &bot.Client{Caches: c, Rest: rest.New(rest.NewClient("x", rest.WithURL(srv.URL)))}
	c.SetSelfUser(discord.OAuth2User{User: discord.User{ID: Bot, Username: "potato", Bot: true}})
	for _, g := range []snowflake.ID{Guild, Other} {
		c.AddGuild(discord.CacheGuild{Guild: discord.Guild{ID: g, Name: "Server " + g.String()[17:]}})
		c.AddRole(discord.Role{ID: g, GuildID: g, Permissions: discord.PermissionSendMessages | discord.PermissionManageRoles | discord.PermissionManageChannels})
	}
	for id, name := range map[snowflake.ID]string{Bot: "potato", Owner: "boss", Member: "alice"} {
		c.AddMember(discord.Member{GuildID: Guild, User: discord.User{ID: id, Username: name, Bot: id == Bot}})
	}
	for ch, g := range map[int]int{Channel: Guild, FarChannel: Other} {
		var tc discord.GuildTextChannel
		if err := json.Unmarshal(fmt.Appendf(nil, `{"id":"%d","guild_id":"%d","type":0,"name":"general"}`, ch, g), &tc); err != nil {
			t.Fatal(err)
		}
		c.AddChannel(tc)
	}
	return b, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := calls
		calls = nil
		return out
	}
}
