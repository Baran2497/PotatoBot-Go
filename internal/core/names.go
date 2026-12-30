package core

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

/* ---------------- users ---------------- */

// Tag is "name#1234" for old accounts, "name" for new ones.
func Tag(u discord.User) string {
	if u.Discriminator != "" && u.Discriminator != "0" {
		return u.Username + "#" + u.Discriminator
	}
	return u.Username
}

func GlobalOrUsername(u discord.User) string {
	if u.GlobalName != nil && *u.GlobalName != "" {
		return *u.GlobalName
	}
	return u.Username
}

func AvatarPNGURL(u discord.User) string {
	if u.Avatar != nil {
		return fmt.Sprintf("https://cdn.discordapp.com/avatars/%d/%s.png?size=256", u.ID, *u.Avatar)
	}
	return fmt.Sprintf("https://cdn.discordapp.com/embed/avatars/%d.png", (uint64(u.ID)>>22)%6)
}

func AvatarURL(u discord.User) string {
	if u.Avatar != nil {
		return fmt.Sprintf("https://cdn.discordapp.com/avatars/%d/%s.webp?size=128", u.ID, *u.Avatar)
	}
	return AvatarPNGURL(u)
}

// AvatarPNG downloads (and caches) a user's avatar, so repeat cards skip the download.
func (b *Bot) AvatarPNG(u discord.User) []byte {
	url := AvatarPNGURL(u)
	b.avatarMu.Lock()
	if data, ok := b.avatars[url]; ok {
		b.avatarMu.Unlock()
		return data
	}
	b.avatarMu.Unlock()
	resp, err := b.HTTP.Get(url)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil
	}
	b.avatarMu.Lock()
	defer b.avatarMu.Unlock()
	if len(b.avatarOrder) >= 300 {
		delete(b.avatars, b.avatarOrder[0])
		b.avatarOrder = b.avatarOrder[1:]
	}
	b.avatars[url] = data
	b.avatarOrder = append(b.avatarOrder, url)
	return data
}

// DisplayName of a message author (server nickname, then display name, then username).
func DisplayName(m discord.Message) string {
	if m.Member != nil && m.Member.Nick != nil && *m.Member.Nick != "" {
		return *m.Member.Nick
	}
	return GlobalOrUsername(m.Author)
}

func MemberName(m discord.Member) string {
	if m.Nick != nil && *m.Nick != "" {
		return *m.Nick
	}
	return GlobalOrUsername(m.User)
}

var idRe = regexp.MustCompile(`^(?:<@!?|<#)?(\d{17,20})>?$`)

func ParseID(s string) snowflake.ID {
	m := idRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	n, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return snowflake.ID(n)
}

// Truncate cuts s to at most n characters.
func Truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

/* ---------------- numbers ---------------- */

// FmtNum: 1234567 -> "1,234,567"
func FmtNum(n int64) string {
	s := strconv.FormatInt(n, 10)
	digits := strings.TrimPrefix(s, "-")
	sign := s[:len(s)-len(digits)]
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return sign + digits
}

// FmtDuration: 185 -> "3:05", 3723 -> "1:02:03"
func FmtDuration(secs uint64) string {
	h, m, s := secs/3600, secs/60%60, secs%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}
