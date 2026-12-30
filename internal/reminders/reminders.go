// Package reminders sends people a message at a time they choose: /remind.
package reminders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/filter"
)

const (
	maxEach = 10  // for each person
	maxText = 900 // fits in a message, also with a backslash before every letter
	longest = 365 * 24 * time.Hour
	retry   = time.Minute
	maxWait = 10 // tries until a server has to be loaded
)

// reminder is a row of the table "reminders", by its ID.
type reminder struct {
	ID      snowflake.ID `json:"id"` // the command's
	User    snowflake.ID `json:"user"`
	Number  int          `json:"number"` // for /remind delete
	Guild   snowflake.ID `json:"guild"`
	Channel snowflake.ID `json:"channel"`
	Text    string       `json:"text"`
	At      time.Time    `json:"at"`

	next  time.Time // when to try; later than At if it didn't work
	tries int
}

type Reminders struct {
	*core.Bot
	mu   sync.Mutex
	all  map[snowflake.ID]reminder
	wake chan struct{} // there's a new one

	begin   sync.Once
	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup
}

func New(b *core.Bot) *Reminders {
	r := &Reminders{Bot: b, all: map[snowflake.ID]reminder{}, wake: make(chan struct{}, 1)}
	r.ctx, r.stop = context.WithCancel(context.Background())
	err := b.DB.Load("reminders", func(k, v string) {
		var one reminder
		if json.Unmarshal([]byte(v), &one) != nil || one.ID.String() != k {
			log.Print("Skipping an unreadable reminder")
			return
		}
		one.next = one.At
		r.all[one.ID] = one
	})
	if err != nil {
		log.Printf("Couldn't read the reminders: %v", err)
	}
	return r
}

func (b *Reminders) Feature() core.Feature {
	return core.Feature{
		Name: "reminders",
		Commands: []core.Command{
			core.Cmd("remind", "Get a reminder later", b.command,
				core.Sub("me", "Remind me of something",
					discord.ApplicationCommandOptionString{Name: "when", Description: "How long from now: 10m, 2h, 3d or 1d12h", Required: true, MaxLength: new(20)},
					discord.ApplicationCommandOptionString{Name: "text", Description: "What to remind you of", Required: true, MaxLength: new(maxText)}),
				core.Sub("list", "Show your reminders"),
				core.Sub("delete", "Delete one of your reminders", core.OptInt("number", "Its number in /remind list", true, 1, 0)),
			),
		},
		Help: map[string][]string{
			core.HelpEveryone: {"`/remind me <when> <text>` `list` `delete` — a message from me later"},
		},
		Events: []bot.EventListener{bot.NewListenerFunc(func(*events.Ready) {
			b.begin.Do(func() { b.running.Go(b.run) }) // it's ready again after every reconnect
		})},
		Stop: func() { b.stop(); b.running.Wait() },
	}
}

/* ---------------- /remind ---------------- */

func (b *Reminders) command(c *core.Ctx) {
	var text string
	var err error
	switch c.Sub() {
	case "me":
		text, err = b.add(reminder{ID: c.Event.ID(), User: c.User.ID, Guild: c.Guild, Channel: c.Channel, Text: strings.TrimSpace(c.Data.String("text"))}, c.Data.String("when"))
	case "list":
		text = "**Your reminders**"
		mine := b.of(c.User.ID)
		if len(mine) == 0 {
			text = "You have no reminders."
		}
		for _, r := range mine {
			text += fmt.Sprintf("\n**#%d** <t:%d:f> (<t:%d:R>)\n%s", r.Number, r.At.Unix(), r.At.Unix(), core.Clean(r.Text, 150))
		}
	case "delete":
		text, err = b.remove(c.User.ID, c.Data.Int("number"))
	default:
		return
	}
	if err != nil {
		c.Fail(err.Error())
		return
	}
	c.Send(core.Reply{Embeds: []discord.Embed{b.Embed(text)}, Ephemeral: true})
}

var (
	whenRe = regexp.MustCompile(`^(?:\d{1,6}[mhd])+$`)
	partRe = regexp.MustCompile(`(\d+)([mhd])`)
)

func parseWhen(s string) (time.Duration, error) {
	s = strings.ToLower(strings.Join(strings.Fields(s), ""))
	if !whenRe.MatchString(s) {
		return 0, errors.New("I don't understand that time. Write something like `10m`, `2h`, `3d` or `1d12h`.")
	}
	minutes := 0
	for _, p := range partRe.FindAllStringSubmatch(s, -1) {
		n, _ := strconv.Atoi(p[1])
		minutes += n * map[string]int{"m": 1, "h": 60, "d": 24 * 60}[p[2]]
	}
	if minutes < 1 || minutes > int(longest/time.Minute) {
		return 0, errors.New("Choose a time between 1 minute and 365 days.")
	}
	return time.Duration(minutes) * time.Minute, nil
}

func (b *Reminders) add(r reminder, when string) (string, error) {
	wait, err := parseWhen(when)
	if err != nil {
		return "", err
	}
	if n := len([]rune(r.Text)); n == 0 || n > maxText {
		return "", fmt.Errorf("The text must have between 1 and %d characters.", maxText)
	}
	r.At = time.Now().Add(wait).Truncate(time.Second)
	r.next = r.At
	b.mu.Lock()
	defer b.mu.Unlock()
	mine := b.ofLocked(r.User)
	if len(mine) >= maxEach {
		return "", fmt.Errorf("You have %d reminders already, that's the most. Delete one first.", maxEach)
	}
	r.Number = 1
	for _, other := range mine {
		r.Number = max(r.Number, other.Number+1)
	}
	v, _ := json.Marshal(r)
	if err := b.DB.Put("reminders", r.ID.String(), string(v)); err != nil {
		log.Printf("Couldn't save a reminder: %v", err)
		return "", errors.New("I couldn't save that. Try it again.")
	}
	b.all[r.ID] = r
	select {
	case b.wake <- struct{}{}:
	default:
	}
	return fmt.Sprintf("⏰ I'll send you a message <t:%d:R>, on <t:%d:f>. (Reminder #%d)", r.At.Unix(), r.At.Unix(), r.Number), nil
}

// of is a person's reminders, the next one first.
func (b *Reminders) of(user snowflake.ID) []reminder {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ofLocked(user)
}

func (b *Reminders) ofLocked(user snowflake.ID) []reminder {
	var out []reminder
	for _, r := range b.all {
		if r.User == user {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, z reminder) int { return a.At.Compare(z.At) })
	return out
}

func (b *Reminders) remove(user snowflake.ID, number int) (string, error) {
	for _, r := range b.of(user) {
		if r.Number == number {
			if err := b.forget(r.ID); err != nil {
				return "", errors.New("I couldn't delete that. Try it again.")
			}
			return fmt.Sprintf("Deleted reminder #%d.", number), nil
		}
	}
	return "", fmt.Errorf("You don't have a reminder #%d. `/remind list` shows yours.", number)
}

func (b *Reminders) forget(id snowflake.ID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.DB.Delete("reminders", id.String()); err != nil {
		log.Printf("Couldn't delete a reminder: %v", err)
		return err
	}
	delete(b.all, id)
	return nil
}

/* ---------------- sending them ---------------- */

func (b *Reminders) run() {
	for {
		now, wait := time.Now(), time.Hour // not longer: a computer can sleep in between
		var due []reminder
		b.mu.Lock()
		for _, r := range b.all {
			if left := r.next.Sub(now); left <= 0 {
				due = append(due, r)
			} else {
				wait = min(wait, left)
			}
		}
		b.mu.Unlock()
		for _, r := range due {
			if b.ctx.Err() != nil {
				return
			}
			b.handle(r)
		}
		if len(due) > 0 {
			continue // that took a while
		}
		select {
		case <-b.ctx.Done():
			return
		case <-b.wake:
		case <-time.After(wait):
		}
	}
}

func (b *Reminders) handle(r reminder) {
	done := b.send(r)
	if b.ctx.Err() != nil && !done {
		return // the bot is stopping; it's sent after the next start
	}
	if done && b.forget(r.ID) == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.all[r.ID]; !ok {
		return // deleted by its owner meanwhile
	}
	if done { // still in the database, but it must not come again and again
		delete(b.all, r.ID)
		return
	}
	r.tries++
	r.next = time.Now().Add(retry)
	b.all[r.ID] = r
}

// refused: did Discord say no? Anything else may work later.
func refused(err error) bool {
	var e *rest.Error
	if !errors.As(err, &e) || e.Response == nil {
		return false
	}
	code := e.Response.StatusCode
	return code >= 400 && code < 500 && code != 401 && code != 429
}

// send tells whether the reminder is dealt with: sent, or there's no way to.
func (b *Reminders) send(r reminder) bool {
	ctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
	defer cancel()
	// Discord posts a message with the same nonce only once, so asking again after a
	// lost answer or a crash doesn't send it twice
	post := func(channel snowflake.ID, text string, ping ...snowflake.ID) error {
		m := discord.NewMessageCreate().WithContent(text).WithAllowedMentions(&discord.AllowedMentions{Users: ping}).WithNonce(r.ID.String()).WithEnforceNonce(true)
		_, err := b.Client.Rest.CreateMessage(channel, m, rest.WithCtx(ctx))
		return err
	}
	dm, err := b.Client.Rest.CreateDMChannel(r.User, rest.WithCtx(ctx))
	if err == nil {
		err = post(dm.ID(), "⏰ **Reminder:** "+r.Text)
	}
	if err == nil {
		return true
	}
	if !refused(err) {
		return false
	}

	// they don't accept private messages
	if _, ok := b.Client.Caches.Guild(r.Guild); !ok { // not loaded yet, or the bot was removed from it
		return r.tries >= maxWait
	}
	rights, err := b.rightsNow(ctx, r)
	if err != nil {
		return false
	}
	if !rights.Has(discord.PermissionViewChannel) {
		log.Print("A reminder couldn't be delivered: no private messages, and they can't see the channel anymore.")
		return true
	}
	text := r.Text
	if b.Cfg.On("filter") { // the bot must not say for them what they can't
		s := b.DB.Settings(uint64(r.Guild))
		if bad, censored := filter.CheckMessage(text, s.FilterBlock, s.FilterAllow); bad {
			text = strings.ReplaceAll(censored, `\*`, "*")
		}
	}
	message := fmt.Sprintf("⏰ <@%d>, your reminder: %s", r.User, core.Clean(text, maxText))
	if !rights.Has(discord.PermissionSendMessages) { // locked, read-only, or they're timed out: then the bot doesn't write for them
		message = fmt.Sprintf("⏰ <@%d>, it's time for your reminder. You can't write here, so I left out the text.", r.User)
	}
	if err = post(r.Channel, message, r.User); err != nil && !refused(err) {
		return false
	} else if err != nil {
		log.Printf("A reminder couldn't be delivered: %v", err)
	}
	return true
}

// rightsNow is what the person may do in the channel where they asked for the
// reminder; nothing if they left the server.
func (b *Reminders) rightsNow(ctx context.Context, r reminder) (discord.Permissions, error) {
	ch, ok := b.Client.Caches.Channel(r.Channel)
	th, isThread := ch.(discord.GuildThread)
	if isThread {
		if th.Type() == discord.ChannelTypeGuildPrivateThread {
			return 0, nil // who is in it isn't known
		}
		ch, ok = b.Client.Caches.Channel(*th.ParentID())
	}
	if !ok || ch.GuildID() != r.Guild {
		return 0, nil
	}
	m, err := b.Client.Rest.GetMember(r.Guild, r.User, rest.WithCtx(ctx)) // with the roles they have now
	if refused(err) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	rights := b.Client.Caches.MemberPermissionsInChannel(ch, *m)
	if isThread { // has its own right for writing
		rights = rights.Remove(discord.PermissionSendMessages)
		if rights.Has(discord.PermissionSendMessagesInThreads) && !th.ThreadMetadata.Locked {
			rights = rights.Add(discord.PermissionSendMessages)
		}
	}
	return rights, nil
}
