package core

// The moderation log: a message in the server's log channel for everything
// moderators, the owner and the swear filter do. The channel is the only copy.

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// LogEntry is one message in the log. What's empty is left out.
type LogEntry struct {
	What    string       // what happened. It may have formatting, so use Clean for names in it
	User    discord.User // to whom
	By      Actor
	Channel snowflake.ID
	Reason  string
	Message string // with the swear words starred out
}

// LogAction posts to the server's log channel, if there's one. It happens in the
// background, so it never holds up or undoes what was done.
func (b *Bot) LogAction(guild snowflake.ID, entries ...LogEntry) {
	b.postLog(b.DB.Settings(uint64(guild)).LogChannel, entries...)
}

func (b *Bot) postLog(channel snowflake.ID, entries ...LogEntry) {
	if channel == 0 {
		return
	}
	now := time.Now()
	b.Logging.Go(func() {
		for _, e := range entries {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			_, err := b.Client.Rest.CreateMessage(channel, discord.NewMessageCreate().WithEmbeds(b.logEmbed(ctx, e).WithTimestamp(now)).
				WithAllowedMentions(&discord.AllowedMentions{}), rest.WithCtx(ctx))
			cancel()
			if err != nil {
				log.Printf("Couldn't post to the moderation log in channel %d: %s", channel, strings.Join(strings.Fields(err.Error()), " "))
			}
		}
	})
}

func (b *Bot) logEmbed(ctx context.Context, e LogEntry) discord.Embed {
	name := func(u discord.User) string {
		if u.Username == "" { // only the id is known
			if found, err := b.Client.Rest.GetUser(u.ID, rest.WithCtx(ctx)); err == nil && found != nil {
				u.Username = found.Username
			}
		}
		return fmt.Sprintf("%s (`%d`)", Clean(cmp.Or(Tag(u), "unknown"), 100), u.ID)
	}
	out := b.Embed("**" + e.What + "**")
	add := func(field, text string, inline bool) {
		if text != "" {
			out = out.AddField(field, text, inline)
		}
	}
	if e.User.ID != 0 {
		add("Member", name(e.User), true)
	}
	switch {
	case e.By.User.ID != 0:
		add("By", name(e.By.User), true)
	case e.By.Owner:
		add("By", "The bot's owner", true)
	default:
		add("By", "Swear filter", true)
	}
	if e.Channel != 0 {
		add("Channel", fmt.Sprintf("<#%d>", e.Channel), true)
	}
	add("Reason", Clean(e.Reason, 400), false)
	add("Message", Clean(e.Message, 400), false)
	return out
}

var formatting = regexp.MustCompile("[\\\\*_~`|<>\\[\\]()#@-]")

// Clean makes text from users harmless inside a message: one line of at most n
// characters (twice that with the backslashes), without formatting, mentions or
// characters that turn the text around.
func Clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) || unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if short := Truncate(s, n); short != s {
		s = short + "…"
	}
	return formatting.ReplaceAllString(s, `\$0`)
}
