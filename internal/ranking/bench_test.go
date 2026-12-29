package ranking

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"potatobot/internal/config"
	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

func BenchmarkHandleXP(b *testing.B) {
	bot := New(core.New(&config.Config{}, coretest.NewDB(b)))                                                 // no cooldown
	bot.DB.UpdateEntry(coretest.Guild, coretest.Member, "alice", func(e *storage.Entry) { e.SetLevel(1e12) }) // never levels up, which would post to Discord
	texts := []string{"hello there, how is everyone doing today?", "I'm fine, thanks!"}
	m := discord.Message{Author: discord.User{ID: coretest.Member, Username: "alice"}}
	for i := 0; b.Loop(); i++ {
		m.Content = texts[i%2] // the same text twice earns nothing
		bot.HandleXP(coretest.Guild, m)
	}
}

func BenchmarkRankCard(b *testing.B) {
	var avatar bytes.Buffer
	if err := png.Encode(&avatar, image.NewRGBA(image.Rect(0, 0, 256, 256))); err != nil {
		b.Fatal(err)
	}
	d := CardData{Name: "Tester", Avatar: avatar.Bytes(), Rank: 1, Level: 42, Points: 300, Needed: 1400, Color: 0x118fff}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := RenderRankCard(d); err != nil {
			b.Fatal(err)
		}
	}
}
