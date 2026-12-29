package filter

// Swear & slur detection (kept identical to the bot's earlier versions).
// Catches leetspeak (sh1t), repeated letters (fuuuck), punctuation
// (f.u.c.k, ||fuck||), spaced letters (f u c k), accents / lookalike letters
// and plurals, while leaving words like "class" or "Scunthorpe" alone.

import (
	_ "embed"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

//go:embed badwords.txt
var badWordsFile string

var badWords = normalizedSet(strings.Split(badWordsFile, "\n"))

// Roots flagged even inside longer words ("motherfucking", "bullshitter").
var filterRoots = []string{"fuck", "shit", "bitch", "nigger", "nigga", "faggot", "whore"}

var charMap = map[rune]rune{
	// leetspeak
	'0': 'o', '1': 'i', '3': 'e', '4': 'a', '5': 's', '7': 't', '8': 'b', '9': 'g',
	'@': 'a', '$': 's', '!': 'i', '|': 'i', '+': 't', '€': 'e', '£': 'l',
	// lookalike (mostly Cyrillic) letters
	'а': 'a', 'е': 'e', 'о': 'o', 'р': 'p', 'с': 'c', 'у': 'y', 'х': 'x',
	'і': 'i', 'к': 'k', 'ѕ': 's', 'ԁ': 'd', 'ɡ': 'g', 'ս': 'u',
}

// NormalizeToken: NFKD → strip accents → lowercase → leet/lookalike map → keep only a-z.
func NormalizeToken(token string) string {
	var b strings.Builder
	for _, c := range norm.NFKD.String(token) { // accents become characters of their own, which aren't a-z
		c = unicode.ToLower(c)
		if m, ok := charMap[c]; ok {
			c = m
		}
		if c >= 'a' && c <= 'z' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func normalizedSet(words []string) map[string]bool {
	set := map[string]bool{}
	for _, w := range words {
		if n := NormalizeToken(w); n != "" {
			set[n] = true
		}
	}
	return set
}

// collapse shortens runs of the same letter to at most keep letters.
func collapse(s string, keep int) string {
	var b strings.Builder
	run := 0
	for i := range len(s) {
		if i > 0 && s[i] != s[i-1] {
			run = 0
		}
		if run++; run <= keep {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// variants are the ways a word may be on the list: repeated letters shortened, plurals removed.
func variants(normed string) []string {
	var out []string
	add := func(s string) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(normed)
	add(collapse(normed, 1))
	add(collapse(normed, 2))
	for _, v := range out { // only the ones so far
		if strings.HasSuffix(v, "ss") {
			continue
		}
		if strings.HasSuffix(v, "es") {
			add(v[:len(v)-2])
		}
		if strings.HasSuffix(v, "s") || strings.HasSuffix(v, "z") {
			add(v[:len(v)-1])
		}
	}
	return out
}

func isZeroWidth(c rune) bool {
	return (c >= 0x200B && c <= 0x200D) || c == 0x2060 || c == 0xFEFF || c == 0xAD
}

// splitKeepSpaces: even indexes are words (the first can be empty), odd ones the spaces between them.
func splitKeepSpaces(s string) []string {
	var parts []string
	start, inSpace := 0, false
	for i, c := range s {
		if sp := unicode.IsSpace(c) && c != 0x85; sp != inSpace { // 0x85 isn't a space in JavaScript, which the first bot used
			parts = append(parts, s[start:i])
			start, inSpace = i, sp
		}
	}
	return append(parts, s[start:])
}

// isBad checks one normalized word. block and allow are the server's own lists.
func isBad(normed string, block, allow map[string]bool) bool {
	if normed == "" || allow[normed] {
		return false
	}
	for _, v := range variants(normed) {
		if allow[v] {
			return false
		}
		if badWords[v] || block[v] {
			return true
		}
	}
	// roots have single or double letters, so one of these has them as they are
	c1, c2 := collapse(normed, 1), collapse(normed, 2)
	return slices.ContainsFunc(filterRoots, func(root string) bool {
		return !allow[root] && (strings.Contains(c1, root) || strings.Contains(c2, root))
	})
}

// CheckMessage returns whether the text has swears/slurs, and a censored copy.
func CheckMessage(content string, block, allow []string) (bool, string) {
	blocked, allowed := normalizedSet(block), normalizedSet(allow)
	parts := splitKeepSpaces(strings.Map(func(r rune) rune {
		if isZeroWidth(r) {
			return -1
		}
		return r
	}, content))
	bad := map[int]bool{} // which parts
	check := func(normed string, which ...int) {
		if isBad(normed, blocked, allowed) {
			for _, i := range which {
				bad[i] = true
			}
		}
	}
	// words of one letter in a row are also checked together: "f u c k"
	var letters string
	var run []int
	endRun := func() {
		if len(run) >= 3 {
			check(letters, run...)
		}
		letters, run = "", nil
	}
	for i := 0; i < len(parts); i += 2 {
		if parts[i] == "" {
			continue // the text starts or ends with a space
		}
		n := NormalizeToken(parts[i])
		check(n, i)
		if len(n) == 1 {
			letters, run = letters+n, append(run, i)
		} else {
			endRun()
		}
	}
	endRun()

	if len(bad) == 0 {
		return false, content
	}
	for i := range bad {
		parts[i] = strings.Repeat(`\*`, utf8.RuneCountInString(parts[i]))
	}
	return true, strings.Join(parts, "")
}
