package ranking

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"sync"
	"testing"
)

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

// Two people can ask for their card at the same time.
func TestCardsAtTheSameTime(t *testing.T) {
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := RenderRankCard(CardData{Name: "Tester", Rank: 1, Level: 42, Points: 300, Needed: 1400}); err != nil {
				t.Error(err)
			}
			if _, err := RenderLevelUp(LevelUpData{Name: "Tester", OldLevel: 4, Level: 5, Points: 120, Needed: 500}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}
