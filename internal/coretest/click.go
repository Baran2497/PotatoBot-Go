package coretest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
)

// Click presses a button like Discord sends it, in any server. It returns the
// answers and the requests to Discord, one per line, like Slash.
func Click(t *testing.T, b *core.Bot, calls func() []string, guild snowflake.ID, by discord.Member, button string) string {
	t.Helper()
	calls()
	raw, _ := json.Marshal(map[string]any{
		"id": snowflake.New(time.Now()), "type": 3, "application_id": snowflake.ID(Bot), "token": "tok", "guild_id": guild,
		"guild": map[string]any{"id": guild}, "channel": map[string]any{"id": snowflake.ID(Channel), "type": 0, "permissions": "0"},
		"member":  map[string]any{"user": map[string]any{"id": by.User.ID, "username": by.User.Username}, "roles": append([]snowflake.ID{}, by.RoleIDs...), "pending": by.Pending, "permissions": "0"},
		"message": map[string]any{"id": "1", "channel_id": snowflake.ID(Channel)},
		"data":    map[string]any{"component_type": 2, "custom_id": button},
	})
	i, err := discord.UnmarshalInteraction(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	Emit(b, &events.ComponentInteractionCreate{
		GenericEvent:         events.NewGenericEvent(b.Client, 0, 0),
		ComponentInteraction: i.(discord.ComponentInteraction),
		Respond: func(kind discord.InteractionResponseType, data discord.InteractionResponseData, _ ...rest.RequestOpt) error {
			j, _ := json.Marshal(data)
			out = append(out, fmt.Sprintf("ANSWER %d %s", kind, j))
			return nil
		},
	})
	return strings.Join(append(out, calls()...), "\n")
}

// Emit passes an event to the features, one after the other.
func Emit(b *core.Bot, e bot.Event) {
	for _, l := range b.Listeners() {
		l.OnEvent(e)
	}
	b.Logging.Wait()
}
