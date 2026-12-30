// Package rolemenu is the message where people pick their own roles, with a button
// for each. It's set up on the dashboard.
package rolemenu

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"potatobot/internal/core"
	"potatobot/internal/storage"
)

const (
	maxRoles = 25 // Discord: 5 rows with 5 buttons
	maxText  = 1000
	prefix   = "pick:"
)

type RoleMenu struct {
	*core.Bot
	menuMu sync.Mutex // one change at a time, or a double click would post two messages
}

func New(b *core.Bot) *RoleMenu { return &RoleMenu{Bot: b} }

func (b *RoleMenu) Feature() core.Feature {
	return core.Feature{Name: "roles", Events: []bot.EventListener{bot.NewListenerFunc(b.click)}}
}

/* ---------------- the buttons ---------------- */

func (b *RoleMenu) click(e *events.ComponentInteractionCreate) {
	id, ours := strings.CutPrefix(e.Data.CustomID(), prefix)
	guild, member := e.GuildID(), e.Member()
	if !ours || guild == nil || member == nil {
		return
	}
	if err := e.DeferCreateMessage(true); err != nil {
		log.Printf("Role button: %v", err)
		return
	}
	text := b.pick(*guild, member.Member, core.ParseID(id))
	if _, err := b.Client.Rest.UpdateInteractionResponse(e.ApplicationID(), e.Token(), discord.NewMessageUpdate().
		WithEmbeds(b.Embed(text)).WithAllowedMentions(&discord.AllowedMentions{})); err != nil {
		log.Printf("Role button: %v", err)
	}
}

// pick gives someone a role, or takes it away if they have it. The button only says
// which one they want; what's on the list decides.
func (b *RoleMenu) pick(guild snowflake.ID, m discord.Member, id snowflake.ID) string {
	const cant = "❌ I can't change that role right now. Please tell whoever runs this bot: the dashboard says why."
	menu := b.DB.Settings(uint64(guild)).RoleMenu
	switch {
	case menu == nil || !slices.Contains(menu.Roles, id):
		return "❌ That role can't be picked anymore."
	case m.Pending:
		return "❌ Accept the server's rules first."
	}
	if !slices.Contains(m.RoleIDs, id) {
		if b.GiveRole(guild, m.User.ID, id, "Picked it themselves") != nil {
			return cant
		}
		return fmt.Sprintf("✅ You have <@&%d> now. Press the button again to remove it.", id)
	}
	// nobody should lose a role with one click that they can't get back with another
	if b.CanGive(guild, id) != nil {
		return cant
	}
	if err := b.Client.Rest.RemoveMemberRole(guild, m.User.ID, id, rest.WithReason("Removed it themselves")); err != nil {
		log.Printf("Role %d in server %d: couldn't take it away: %v", id, guild, err)
		return cant
	}
	return fmt.Sprintf("✅ You don't have <@&%d> anymore.", id)
}

/* ---------------- setting it up, on the dashboard ---------------- */

// SetMenu posts the message, or changes the one that's there. Only for the bot's
// owner: the dashboard checks that.
func (b *RoleMenu) SetMenu(guild snowflake.ID, by core.Actor, channel snowflake.ID, text string, roles []snowflake.ID) (string, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return "", errors.New("Write a short text first.")
	case len([]rune(text)) > maxText:
		return "", fmt.Errorf("The text can have at most %d characters.", maxText)
	case len(roles) == 0:
		return "", errors.New("Choose at least one role.")
	case len(roles) > maxRoles:
		return "", fmt.Errorf("Choose at most %d roles.", maxRoles)
	}
	var rows []discord.LayoutComponent
	var buttons []discord.InteractiveComponent
	for i, id := range roles {
		if slices.Contains(roles[:i], id) {
			return "", errors.New("Each role can only be there once.")
		}
		if err := b.ChooseRole(guild, id); err != nil {
			return "", err
		}
		role, _ := b.Client.Caches.Role(guild, id)
		buttons = append(buttons, discord.NewSecondaryButton(core.Truncate(role.Name, 80), fmt.Sprint(prefix, id)))
	}
	for row := range slices.Chunk(buttons, 5) {
		rows = append(rows, discord.NewActionRow(row...))
	}
	if err := b.CanPost(guild, channel); err != nil {
		return "", err
	}

	b.menuMu.Lock()
	defer b.menuMu.Unlock()
	old := b.DB.Settings(uint64(guild)).RoleMenu
	menu := storage.RoleMenu{Channel: channel, Text: text, Roles: roles}
	nobody := &discord.AllowedMentions{}
	if old != nil && old.Channel == channel {
		_, err := b.Client.Rest.UpdateMessage(channel, old.Message, discord.NewMessageUpdate().WithContent(text).WithComponents(rows...).WithAllowedMentions(nobody))
		if err != nil && !rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMessage) {
			return "", fmt.Errorf("Discord didn't let me change the message: %s", core.Clean(err.Error(), 200))
		} else if err == nil {
			menu.Message = old.Message
		}
	}
	if menu.Message == 0 {
		m, err := b.Client.Rest.CreateMessage(channel, discord.NewMessageCreate().WithContent(text).WithComponents(rows...).WithAllowedMentions(nobody))
		if err != nil {
			return "", fmt.Errorf("Discord didn't let me post the message: %s", core.Clean(err.Error(), 200))
		}
		menu.Message = m.ID
	}
	b.DB.UpdateSettings(uint64(guild), func(s *storage.GuildSettings) { s.RoleMenu = &menu })
	b.LogAction(guild, core.LogEntry{What: fmt.Sprintf("🎭 Pick-your-own roles changed: %d role(s)", len(roles)), Channel: channel, By: by})
	done := fmt.Sprintf("People can pick their roles in <#%d> now.", channel)
	if old != nil && old.Channel != channel && !b.deleteMessage(old) {
		done += " I couldn't delete the old message. Its buttons still work for the roles on the new list."
	}
	return done, nil
}

// RemoveMenu deletes the message. Everyone keeps the roles they have.
func (b *RoleMenu) RemoveMenu(guild snowflake.ID, by core.Actor) (string, error) {
	b.menuMu.Lock()
	defer b.menuMu.Unlock()
	old := b.DB.Settings(uint64(guild)).RoleMenu
	if old == nil {
		return "", errors.New("There's no message to remove.")
	}
	b.DB.UpdateSettings(uint64(guild), func(s *storage.GuildSettings) { s.RoleMenu = nil })
	b.LogAction(guild, core.LogEntry{What: "🎭 Pick-your-own roles removed", Channel: old.Channel, By: by})
	if !b.deleteMessage(old) {
		return "The buttons don't work anymore, but I couldn't delete the message. Delete it on Discord.", nil
	}
	return "The message is gone. Everyone keeps the roles they picked.", nil
}

// deleteMessage tells whether it's gone; it may have been before.
func (b *RoleMenu) deleteMessage(m *storage.RoleMenu) bool {
	err := b.Client.Rest.DeleteMessage(m.Channel, m.Message)
	return err == nil || rest.IsJSONErrorCode(err, rest.JSONErrorCodeUnknownMessage, rest.JSONErrorCodeUnknownChannel)
}

// MenuProblems is why people can't pick their roles.
func (b *RoleMenu) MenuProblems(guild snowflake.ID) []string {
	out := []string{}
	menu := b.DB.Settings(uint64(guild)).RoleMenu
	if menu == nil {
		return out
	}
	if ch, ok := b.Client.Caches.Channel(menu.Channel); !ok || ch.GuildID() != guild {
		out = append(out, "The channel with the message was deleted. Choose another one.")
	}
	for _, id := range menu.Roles {
		if why := b.RoleProblem(guild, id); why != "" {
			out = append(out, why)
		}
	}
	return out
}
