// Package example is a small feature to copy: one command, /roll. It's switched
// off, because nobody needs it. docs/add-a-feature.md goes through it.
package example

import (
	"fmt"
	"math/rand/v2"

	"potatobot/internal/core"
)

// Example has what the feature needs to remember between commands: nothing yet.
type Example struct {
	*core.Bot // the settings, the database and Discord
}

func New(b *core.Bot) *Example { return &Example{Bot: b} }

// Feature is what features.go puts in its list.
func (e *Example) Feature() core.Feature {
	return core.Feature{
		Name: "example", // its switch, see internal/config/features.go
		Commands: []core.Command{
			core.Cmd("roll", "Roll a dice", e.roll, core.OptInt("sides", "How many sides (6 if you leave it out)", false, 2, 1000)),
		},
		Help: map[string][]string{core.HelpEveryone: {"`/roll [sides]` — roll a dice"}},
	}
}

func (e *Example) roll(c *core.Ctx) {
	sides, given := c.Data.OptInt("sides")
	if !given {
		sides = 6
	}
	c.OK(fmt.Sprintf("🎲 You rolled a **%d** (1 to %d).", rand.IntN(sides)+1, sides))
}
