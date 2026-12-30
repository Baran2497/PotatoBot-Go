package coretest

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
)

// changing is what differs from run to run: times, new message ids and signed links.
var changing = regexp.MustCompile(`20\d\d-\d\d-\d\dT[\d:.]+(?:Z|[+-]\d\d:\d\d)|"messages":\[[^\]]*\]|\d{18,}\.\d+\.\d{10}\.[0-9a-f]{64}`)

// RoleID and ChannelID are options for Slash. A plain snowflake.ID is a user.
type (
	RoleID    snowflake.ID
	ChannelID snowflake.ID
)

// tidyCall leaves out the uploaded pictures.
func tidyCall(c string) string {
	if _, form, ok := strings.Cut(c, `name="payload_json"`); ok {
		start, _, _ := strings.Cut(c, " --")
		_, form, _ = strings.Cut(form, "{")
		form, _, _ = strings.Cut(form, "\r\n")
		c = start + " +file {" + form
	}
	return strings.TrimSpace(c)
}

// Slash runs a command like Discord sends it. It returns the answers and the
// requests to Discord, one per line: Slash(t, b, calls, Member, "mod kick", "user", id).
func Slash(t *testing.T, b *core.Bot, calls func() []string, by snowflake.ID, command string, opts ...any) string {
	t.Helper()
	calls()
	person := func(id snowflake.ID) map[string]any {
		m, _ := b.Client.Caches.Member(Guild, id)
		return map[string]any{"id": id, "username": m.User.Username, "discriminator": "0", "bot": id == Bot}
	}
	// like Discord, it says which roles they have now, and what they may do in a channel
	who, _ := b.Client.Caches.Member(Guild, by)
	may := func(channel snowflake.ID) discord.Permissions {
		ch, ok := b.Client.Caches.Channel(channel)
		if !ok {
			return 0
		}
		return b.Client.Caches.MemberPermissionsInChannel(ch, who)
	}
	options := []any{}
	users, roles, channels := map[string]any{}, map[string]any{}, map[string]any{}
	for i := 0; i < len(opts); i += 2 {
		o := map[string]any{"name": opts[i], "value": opts[i+1]}
		switch v := opts[i+1].(type) {
		case string:
			o["type"] = 3
		case int:
			o["type"] = 4
		case bool:
			o["type"] = 5
		case float64:
			o["type"] = 10
		case snowflake.ID:
			o["type"] = 6
			users[v.String()] = person(v)
		case ChannelID:
			id := snowflake.ID(v)
			o["type"], o["value"] = 7, id
			channels[id.String()] = map[string]any{"id": id, "type": 0, "permissions": may(id)}
		case RoleID:
			id := snowflake.ID(v)
			o["type"], o["value"] = 8, id
			roles[id.String()] = map[string]any{"id": id, "permissions": "0"}
		}
		options = append(options, o)
	}
	name, sub, _ := strings.Cut(command, " ")
	if sub != "" {
		options = []any{map[string]any{"name": sub, "type": 1, "options": options}}
	}
	raw, _ := json.Marshal(map[string]any{
		"id": snowflake.New(time.Now()), "type": 2, "application_id": snowflake.ID(Bot), "token": "tok", "guild_id": snowflake.ID(Guild),
		"guild":   map[string]any{"id": snowflake.ID(Guild)},
		"channel": map[string]any{"id": snowflake.ID(Channel), "type": 0, "permissions": may(Channel)},
		"member":  map[string]any{"user": person(by), "roles": append([]snowflake.ID{}, who.RoleIDs...), "permissions": may(Channel)},
		"data":    map[string]any{"id": "1", "type": 1, "name": name, "options": options, "resolved": map[string]any{"users": users, "roles": roles, "channels": channels}},
	})
	i, err := discord.UnmarshalInteraction(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	b.HandleSlash(&events.ApplicationCommandInteractionCreate{
		GenericEvent:                  events.NewGenericEvent(b.Client, 0, 0),
		ApplicationCommandInteraction: i.(discord.ApplicationCommandInteraction),
		Respond: func(kind discord.InteractionResponseType, data discord.InteractionResponseData, _ ...rest.RequestOpt) error {
			j, _ := json.Marshal(data)
			out = append(out, fmt.Sprintf("ANSWER %d %s", kind, j))
			return nil
		},
	})
	b.Logging.Wait()
	for _, c := range calls() {
		out = append(out, tidyCall(c))
	}
	text := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(strings.Join(out, "\n"))
	return changing.ReplaceAllString(text, "…")
}
