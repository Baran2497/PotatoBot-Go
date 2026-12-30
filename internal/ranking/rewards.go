package ranking

// Level rewards: roles for reaching a level, chosen on the dashboard. The bot gives
// them, but never takes one away.

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

const maxRewards = 25

// SetReward gives a role from a level on; level 0 stops giving it. Only for the
// bot's owner: the dashboard checks that.
func (b *Ranking) SetReward(guild snowflake.ID, by core.Actor, role snowflake.ID, level int64) (string, error) {
	r, _ := b.Client.Caches.Role(guild, role)
	name := core.Clean(cmp.Or(r.Name, "a deleted role"), 100)
	text := fmt.Sprintf("People get **%s** at level %s now.", name, core.FmtNum(level))
	what := fmt.Sprintf("🎁 Level reward: %s at level %s", name, core.FmtNum(level))
	if level == 0 {
		text, what = fmt.Sprintf("**%s** isn't a level reward anymore. Whoever has it keeps it.", name), "🎁 Not a level reward anymore: "+name
	} else if err := b.ChooseRole(guild, role); err != nil {
		return "", err
	}
	var err error
	b.DB.UpdateSettings(uint64(guild), func(s *storage.GuildSettings) {
		others := slices.DeleteFunc(slices.Clone(s.Rewards), func(r storage.Reward) bool { return r.Role == role })
		switch {
		case level == 0 && len(others) == len(s.Rewards):
			err = errors.New("That role isn't a level reward.")
			return
		case level > 0 && len(others) >= maxRewards:
			err = fmt.Errorf("A server can have at most %d level rewards. Remove one first.", maxRewards)
			return
		case level > 0:
			others = append(others, storage.Reward{Level: level, Role: role})
		}
		slices.SortStableFunc(others, func(a, z storage.Reward) int { return cmp.Compare(a.Level, z.Level) })
		s.Rewards = others
	})
	if err != nil {
		return "", err
	}
	b.LogAction(guild, core.LogEntry{What: what, By: by})
	return text, nil
}

// reward gives someone the roles up to their level that they don't have yet. That
// happens in the background; the channel then gets the names of the new ones (nil
// = nothing to give). has is used if the bot doesn't know the member yet.
func (b *Ranking) reward(guild, user snowflake.ID, has []snowflake.ID, level int64) <-chan []string {
	rewards := b.DB.Settings(uint64(guild)).Rewards
	if len(rewards) == 0 {
		return nil
	}
	if m, ok := b.Client.Caches.Member(guild, user); ok {
		has = m.RoleIDs
	}
	missing := slices.DeleteFunc(rewards, func(r storage.Reward) bool {
		return r.Level > level || slices.Contains(has, r.Role) || b.RoleFailed(r.Role)
	})
	if len(missing) == 0 {
		return nil
	}
	done := make(chan []string, 1)
	b.Logging.Go(func() {
		var names []string
		for _, r := range missing {
			if b.GiveRole(guild, user, r.Role, fmt.Sprintf("Reached level %d", r.Level)) == nil {
				if role, ok := b.Client.Caches.Role(guild, r.Role); ok {
					names = append(names, "**"+core.Clean(role.Name, 50)+"**")
				}
			}
		}
		done <- names
	})
	return done
}

// newRoles is the end of a level-up message. It doesn't wait long for Discord: then
// the roles just aren't mentioned.
func newRoles(roles <-chan []string) string {
	if roles == nil {
		return ""
	}
	select {
	case names := <-roles:
		if len(names) == 1 {
			return " New role: " + names[0]
		} else if len(names) > 1 {
			return core.Truncate(" New roles: "+strings.Join(names, ", "), 1500)
		}
	case <-time.After(2 * time.Second):
	}
	return ""
}
