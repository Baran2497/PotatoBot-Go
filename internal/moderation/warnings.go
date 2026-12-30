package moderation

// Warnings by moderators: /mod warn, history and unwarn. The swear filter counts
// its own, and these never punish anyone by themselves.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

const maxWarnings = 50 // for each person in each server

// record is a row of the table "modwarnings", key "<server>-<user>".
type record struct {
	Last     int       `json:"last"` // the newest number, so none is used twice
	Warnings []warning `json:"warnings"`
}

type warning struct {
	Number int          `json:"number"`
	By     snowflake.ID `json:"by"`
	At     time.Time    `json:"at"`
	Reason string       `json:"reason"`
}

var errRecord = errors.New("I couldn't read or save the warnings. The bot's log has the details.")

func (b *Moderation) warnings(g, user snowflake.ID) (r record, err error) {
	v, err := b.DB.Get("modwarnings", storage.Key(uint64(g), uint64(user)))
	if err == nil && v != "" {
		err = json.Unmarshal([]byte(v), &r)
	}
	if err != nil { // never start over: that would lose what's there
		log.Printf("Couldn't read someone's warnings: %v", err)
		err = errRecord
	}
	return r, err
}

func (b *Moderation) saveWarnings(g, user snowflake.ID, r record) error {
	k := storage.Key(uint64(g), uint64(user))
	v, _ := json.Marshal(r)
	err := b.DB.Put("modwarnings", k, string(v))
	if err != nil {
		log.Printf("Couldn't save someone's warnings: %v", err)
		return errRecord
	}
	return nil
}

// warn returns the new warning's number.
func (b *Moderation) warn(g, user, by snowflake.ID, reason string) (int, error) {
	b.warnMu.Lock()
	defer b.warnMu.Unlock()
	r, err := b.warnings(g, user)
	if err != nil {
		return 0, err
	}
	if len(r.Warnings) >= maxWarnings {
		return 0, fmt.Errorf("They have %d warnings already, that's the most I can save. Remove an old one with `/mod unwarn`.", maxWarnings)
	}
	r.Last++
	r.Warnings = append(r.Warnings, warning{Number: r.Last, By: by, At: time.Now(), Reason: reason})
	return r.Last, b.saveWarnings(g, user, r)
}

// unwarn returns the warning it removed.
func (b *Moderation) unwarn(g, user snowflake.ID, number int) (warning, error) {
	b.warnMu.Lock()
	defer b.warnMu.Unlock()
	r, err := b.warnings(g, user)
	if err != nil {
		return warning{}, err
	}
	i := slices.IndexFunc(r.Warnings, func(w warning) bool { return w.Number == number })
	if i < 0 {
		return warning{}, fmt.Errorf("They have no warning #%d. `/mod history` shows the numbers.", number)
	}
	w := r.Warnings[i]
	r.Warnings = slices.Delete(r.Warnings, i, i+1)
	return w, b.saveWarnings(g, user, r)
}

// history is /mod history: the newest warnings, and all of them in a file if they
// don't fit in a message.
func (b *Moderation) history(c *core.Ctx) {
	u := c.Data.User("user")
	r, err := b.warnings(c.Guild, u.ID)
	if err != nil {
		c.Fail(err.Error())
		return
	}
	text := fmt.Sprintf("**%s** has %d warning(s) from moderators.\nThe swear filter counts %d of its own.\n", core.Clean(core.Tag(u), 100), len(r.Warnings),
		b.DB.Warnings(uint64(c.Guild), uint64(u.ID)))
	var all strings.Builder
	fits := true
	for _, w := range slices.Backward(r.Warnings) {
		fmt.Fprintf(&all, "#%d, %s, by %d: %s\n", w.Number, w.At.UTC().Format("2006-01-02 15:04 UTC"), w.By, strings.Join(strings.Fields(w.Reason), " "))
		line := fmt.Sprintf("\n**#%d** <t:%d:f> by <@%d>\n%s\n", w.Number, w.At.Unix(), w.By, core.Clean(w.Reason, 400))
		if fits = fits && len([]rune(text+line)) < 4000; fits {
			text += line
		}
	}
	reply := core.Reply{Ephemeral: true}
	if !fits {
		text += "\nThe rest is in the file."
		reply.Files = []*discord.File{discord.NewFile("warnings.txt", "", strings.NewReader(all.String()))}
	}
	reply.Embeds = []discord.Embed{b.Embed(text)}
	c.Send(reply)
}
