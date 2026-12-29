package filter

import (
	"strings"
	"testing"
)

// The code that runs for every message, song and audio frame:
// go test -tags nolibopusfile -run '^$' -bench . -benchmem -count 6 .

func BenchmarkCheckMessage(b *testing.B) {
	clean := "hey everyone, did you see the class schedule for next week? it looks pretty good"
	for name, msg := range map[string]string{
		"clean": clean,
		"bad":   "well f u c k that, what a load of sh1t",
		"long":  strings.Repeat(clean+" ", 25)[:2000],
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				CheckMessage(msg, []string{"potato"}, []string{"hell", "damn"})
			}
		})
	}
}
