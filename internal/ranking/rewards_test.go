package ranking

import (
	"net/http"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/coretest"
	"potatobot/internal/storage"
)

func TestRewards(t *testing.T) {
	plain, calls := coretest.Discord(t)
	b := New(plain)
	b.HTTP = &http.Client{Transport: offline{}}
	coretest.RaiseBot(plain)
	boss := core.Actor{Owner: true}
	set := func(role snowflake.ID, level int64, want string) {
		t.Helper()
		text, err := b.SetReward(coretest.Guild, boss, role, level)
		if err != nil {
			text = err.Error()
		}
		if !strings.Contains(text, want) {
			t.Errorf("role %d at level %d: %s", role, level, text)
		}
	}
	for i := range snowflake.ID(26) {
		coretest.AddRole(plain, 700+i, "@everyone "+i.String(), 1, 0)
	}
	texts := 0
	say := func(level int64, points int64, has ...snowflake.ID) string {
		t.Helper()
		b.DB.UpdateEntry(coretest.Guild, coretest.Member, "", func(e *storage.Entry) { e.SetLevel(level); e.AddPoints(points) })
		coretest.AddMember(plain, coretest.Member, "alice", has...)
		calls()
		texts++
		b.HandleXP(coretest.Guild, discord.Message{ID: 7, ChannelID: coretest.Channel, Content: strings.Repeat("x", texts), Author: discord.User{ID: coretest.Member, Username: "alice"}})
		b.Logging.Wait()
		return strings.Join(calls(), "\n")
	}
	const put = "PUT /guilds/100000000000000001/members/200000000000000003/roles/"
	if got := say(9, 0); got != "" {
		t.Errorf("without rewards: %s", got)
	}

	set(705, 5, "at level 5")
	set(702, 2, "at level 2")
	set(703, 3, "at level 3")
	if got := say(4, storage.Needed(4)-1, 702); !strings.Contains(got, put+"703") || !strings.Contains(got, put+"705") || strings.Contains(got, put+"702") ||
		!strings.Contains(got, `New roles: **\\@everyone 3**, **\\@everyone 5**`) || !strings.Contains(got, `"allowed_mentions":{"parse":null,"roles":null,"users":["200000000000000003"]`) {
		t.Errorf("level 5: %.1500s", got)
	}
	if got := say(4, 0, 702); !strings.Contains(got, put+"703") || strings.Contains(got, put+"705") || strings.Contains(got, "/messages") {
		t.Errorf("without a level-up: %s", got)
	}
	if got := say(9, 0, 702, 703, 705); got != "" {
		t.Errorf("has them all: %s", got)
	}
	if got := say(1, 0, 705); got != "" {
		t.Errorf("too high a role is taken away: %s", got)
	}

	// after the owner changes one rank, and not for bots or people who aren't there
	coretest.AddMember(plain, coretest.Member, "alice")
	calls()
	for _, u := range []discord.User{{ID: coretest.Member}, {ID: 9}, {ID: coretest.Bot, Bot: true}} {
		_, _ = b.EditRank(coretest.Guild, u, RankRequest{Action: "setlevel", Level: 3})
	}
	b.Logging.Wait()
	if got := calls(); len(got) != 2 || !strings.Contains(got[0], put+"702") || !strings.Contains(got[1], put+"703") {
		t.Errorf("after an edit: %v", got)
	}

	// risky when it's chosen, or later: people already have the level then
	coretest.AddRole(plain, 740, "Helpers", 1, discord.PermissionKickMembers)
	set(740, 2, "I can't give people **Helpers**")
	coretest.AddRole(plain, 702, "Two", 1, discord.PermissionBanMembers)
	if got := say(2, 0); strings.Contains(got, "/roles/") {
		t.Errorf("a role that became risky: %s", got)
	}
	coretest.AddRole(plain, 702, "Two", 1, 0)

	// what Discord refuses isn't tried again with every message
	tries := 0
	coretest.Answer(plain, func(call string) (int, string) {
		if strings.Contains(call, "/roles/") {
			tries++
			return 403, `{"code":50013,"message":"no"}`
		}
		return 0, ""
	})
	for range 3 {
		say(2, 0)
	}
	if tries != 1 {
		t.Errorf("asked %d times", tries)
	}

	// limits and removing
	set(702, 0, "isn't a level reward anymore")
	set(702, 0, "isn't a level reward.")
	for i := range snowflake.ID(23) {
		if i != 2 && i != 3 && i != 5 {
			set(700+i, 9, "at level 9")
		}
	}
	for _, i := range []snowflake.ID{702, 723, 724} {
		set(i, 9, "at level 9")
	}
	set(725, 9, "at most 25")
	set(705, 8, "at level 8") // changing one is still possible
	if s := b.DB.Settings(coretest.Guild).Rewards; len(s) != 25 || s[0].Level != 3 || s[1] != (storage.Reward{Level: 8, Role: 705}) {
		t.Errorf("%d: %+v", len(s), s)
	}
	if _, err := b.SetStaff(coretest.Guild, boss, "add", 705); err == nil || !strings.Contains(err.Error(), "with the level rewards") {
		t.Errorf("a reward becomes a moderator role: %v", err)
	}
}
