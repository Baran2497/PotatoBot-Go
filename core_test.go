package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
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

func TestLevelCurve(t *testing.T) {
	if Needed(1) != 400 || Needed(4) != 500 {
		t.Fatal("curve")
	}
	e := NewEntry(1, 2)
	if g := e.AddPoints(1000); g != 2 || e.Level != 3 || e.Points != 200 {
		t.Errorf("add: %+v %d", e, g)
	}
	if l := e.RemovePoints(900); l != 2 || e.Level != 1 || e.Points != 100 {
		t.Errorf("remove: %+v %d", e, l)
	}
	e.RemovePoints(5000)
	if e.Level != 1 || e.Points != 0 {
		t.Errorf("floor: %+v", e)
	}
}

func TestReadsOldJSON(t *testing.T) {
	var e Entry
	err := json.Unmarshal([]byte(`{"user":"1","usertag":"a#1","xpcounter":1,"guild":"2","points":69.0,"neededpoints":400,"level":158389682968204,"oldmessage":"x"}`), &e)
	if err != nil || e.Points != 69 || e.Level != 158389682968204 || e.User != "1" {
		t.Errorf("%+v %v", e, err)
	}
}

func TestCards(t *testing.T) {
	out := os.Getenv("CARD_OUT")
	// fake avatar: half orange, half white
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			c := color.RGBA{255, 140, 0, 255}
			if x >= 32 {
				c = color.RGBA{255, 255, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	var av bytes.Buffer
	_ = png.Encode(&av, img)
	card, err := RenderRankCard(CardData{Name: "Tester 🥔", Discriminator: "#1234", Avatar: av.Bytes(), Rank: 1, Level: 42, Points: 300, Needed: 1400, Color: 0x118fff})
	if err != nil || len(card) < 100 {
		t.Fatal(err)
	}
	up, err := RenderLevelUp(LevelUpData{Name: "Tester", OldLevel: 4, Level: 5, Points: 120, Needed: 500, Color: 0x118fff})
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		_ = os.WriteFile(out+"/go_card.png", card, 0o644)
		_ = os.WriteFile(out+"/go_levelup.png", up, 0o644)
	}
	if Abbrev(1200) != "1.2K" || Abbrev(158389682968204) != "158.4T" || Abbrev(999) != "999" {
		t.Error("abbrev")
	}
}
