package main

import (
	"encoding/json"
	"os"
	"testing"
)

// Writes random messages + Go results so scripts can compare with the JS reference.
// PARITY_OUT=/path go test -run TestParityDump
func TestParityDump(t *testing.T) {
	out := os.Getenv("PARITY_OUT")
	if out == "" {
		t.Skip()
	}
	pieces := []string{"hello", "class", "fuck", "sh1t", "a55", "b!tch", "f", "u", "c", "k", "s", "h", "i", "t",
		"Niger", "assess", "pass", "fuuuck", "ｆｕｃｋ", "fück", "fаggot", "🥔", "**", "||", "...",
		"kikes", "hell", "damn", "potato", "​", "é", "Ü", "123", "@$$", "nigga", "whores"}
	seps := []string{" ", "  ", "\t", "\n", "", " ", "　"}
	seed := uint64(42)
	rnd := func(n int) int { seed = (seed*1103515245 + 12345) % 2147483648; return int(seed % uint64(n)) }
	type row struct {
		Text     string   `json:"text"`
		Block    []string `json:"block"`
		Allow    []string `json:"allow"`
		Flagged  bool     `json:"flagged"`
		Censored string   `json:"censored"`
	}
	lists := [][2][]string{{nil, nil}, {{"potato"}, {"hell", "damn"}}, {nil, {"fuck"}}}
	var rows []row
	for _, l := range lists {
		for i := 0; i < 20000; i++ {
			s := ""
			for n := rnd(12); n > 0; n-- {
				s += pieces[rnd(len(pieces))] + seps[rnd(len(seps))]
			}
			f, c := CheckMessage(s, l[0], l[1])
			rows = append(rows, row{s, l[0], l[1], f, c})
		}
	}
	b, _ := json.Marshal(rows)
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
