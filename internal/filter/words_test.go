package filter

import (
	"testing"
)

func flagged(s string) bool { f, _ := CheckMessage(s, nil, nil); return f }

func TestFilterCatchesTricks(t *testing.T) {
	for _, s := range []string{"fuck you", "f u c k off", "sh1t", "fuuuuck", "a55", "||fuck||", "fück", "fаggot",
		"motherfucking", "bitches", "kikes", "​f​uck", "asses", "dicks"} {
		if !flagged(s) {
			t.Errorf("not flagged: %q", s)
		}
	}
}

func TestFilterNoFalsePositives(t *testing.T) {
	for _, s := range []string{"hello class, assess the bass", "Scunthorpe", "Niger and Nigeria", "as I said",
		"pass the glasses", "assume nothing", "this hit hard", "cocktail party", "Dickens", "masses", "passes", "glass"} {
		if flagged(s) {
			t.Errorf("false positive: %q", s)
		}
	}
}

func TestFilterCensorAndCustomLists(t *testing.T) {
	if _, c := CheckMessage("you sh1t", nil, nil); c != `you \*\*\*\*` {
		t.Errorf("censored = %q", c)
	}
	if f, _ := CheckMessage("damn it", nil, []string{"damn"}); f {
		t.Error("allowword didn't work")
	}
	if f, _ := CheckMessage("potato", []string{"potato"}, nil); !f {
		t.Error("blockword didn't work")
	}
}
