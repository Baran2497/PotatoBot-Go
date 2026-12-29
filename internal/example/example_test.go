package example

import (
	"strings"
	"testing"

	"potatobot/internal/coretest"
)

func TestRoll(t *testing.T) {
	b, calls := coretest.Discord(t) // a bot on a pretend Discord
	b.Cfg.Features = map[string]bool{"example": true}
	b.Use(New(b).Feature())

	if got := coretest.Slash(t, b, calls, coretest.Member, "roll"); !strings.Contains(got, "(1 to 6)") {
		t.Errorf("/roll: %s", got)
	}
	for range 50 {
		got := coretest.Slash(t, b, calls, coretest.Member, "roll", "sides", 2)
		if !strings.Contains(got, "**1** (1 to 2)") && !strings.Contains(got, "**2** (1 to 2)") {
			t.Fatalf("/roll sides:2: %s", got)
		}
	}
}
