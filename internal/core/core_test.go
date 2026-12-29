package core_test

import (
	"testing"

	"github.com/disgoorg/disgo/discord"

	"potatobot/internal/coretest"
)

// Someone who left while the bot was away must not count as a member anymore.
func TestForgetWhoLeft(t *testing.T) {
	b, _ := coretest.Discord(t) // its server has alice and the bot
	const left = 200000000000000008
	b.Client.Caches.AddMember(discord.Member{GuildID: coretest.Guild, User: discord.User{ID: left, Username: "gone"}})
	b.ForgetWhoLeft(coretest.Guild)
	if _, ok := b.Client.Caches.Member(coretest.Guild, left); ok {
		t.Error("still a member after leaving")
	}
	if _, ok := b.Client.Caches.Member(coretest.Guild, coretest.Member); !ok {
		t.Error("forgot someone who's still there")
	}
}
