package main

// Swear & slur detection (kept identical to the bot's earlier versions).
// Catches leetspeak (sh1t), repeated letters (fuuuck), punctuation
// (f.u.c.k, ||fuck||), spaced letters (f u c k), accents / lookalike letters
// and plurals, while leaving words like "class" or "Scunthorpe" alone.

import (
	_ "embed"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

//go:embed assets/badwords.txt
var badWordsFile string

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
	for _, c := range norm.NFKD.String(token) {
		if c >= 0x300 && c <= 0x36f {
			continue
		}
		for _, lc := range strings.ToLower(string(c)) {
			if m, ok := charMap[lc]; ok {
				lc = m
			}
			if lc >= 'a' && lc <= 'z' {
				b.WriteRune(lc)
			}
		}
	}
	return b.String()
}

// collapse shortens runs of the same letter; keep = 1 or 2.
func collapse(s string, keep int) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		j := i
		for j < len(s) && s[j] == s[i] {
			j++
		}
		n := 1
		if keep == 2 {
			n = min(j-i, 2)
		}
		for k := 0; k < n; k++ {
			b.WriteByte(s[i])
		}
		i = j
	}
	return b.String()
}

func hasDouble(s string) bool {
	for i := 1; i < len(s); i++ {
		if s[i] == s[i-1] {
			return true
		}
	}
	return false
}

func variants(normed string) []string {
	out := []string{}
	add := func(s string) {
		for _, x := range out {
			if x == s {
				return
			}
		}
		out = append(out, s)
	}
	add(normed)
	add(collapse(normed, 1))
	add(collapse(normed, 2))
	base := append([]string(nil), out...)
	for _, v := range base {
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

// JavaScript's \s character class (kept identical to the original bot).
func isJSSpace(c rune) bool {
	switch {
	case c == '\t', c == '\n', c == '\v', c == '\f', c == '\r', c == ' ', c == 0xA0, c == 0x1680,
		c >= 0x2000 && c <= 0x200A, c == 0x2028, c == 0x2029, c == 0x202F, c == 0x205F, c == 0x3000, c == 0xFEFF:
		return true
	}
	return false
}

func isZeroWidth(c rune) bool {
	return (c >= 0x200B && c <= 0x200D) || c == 0x2060 || c == 0xFEFF || c == 0xAD
}

// splitKeepSpaces is str.split(/(\s+)/): even indexes are words, odd are spaces.
func splitKeepSpaces(s string) []string {
	parts := []string{}
	start, inSpace := 0, false
	for i, c := range s {
		sp := isJSSpace(c)
		if sp != inSpace {
			parts = append(parts, s[start:i])
			start, inSpace = i, sp
		}
	}
	parts = append(parts, s[start:])
	if inSpace {
		parts = append(parts, "")
	}
	return parts
}

type wordFilter struct {
	words map[string]bool
	roots []string
}

var (
	filterOnce sync.Once
	theFilter  *wordFilter
)

func globalFilter() *wordFilter {
	filterOnce.Do(func() {
		f := &wordFilter{words: map[string]bool{}, roots: filterRoots}
		for _, w := range strings.Split(badWordsFile, "\n") {
			if n := NormalizeToken(w); n != "" {
				f.words[n] = true
			}
		}
		theFilter = f
	})
	return theFilter
}

type lists struct {
	f            *wordFilter
	block, allow map[string]bool
}

func (l *lists) inWords(w string) bool {
	return (l.f.words[w] || l.block[w]) && !l.allow[w]
}

func (f *wordFilter) isBad(normed string, l *lists) bool {
	if normed == "" || l.allow[normed] {
		return false
	}
	for _, v := range variants(normed) {
		if l.allow[v] {
			return false
		}
		if l.inWords(v) {
			return true
		}
	}
	c1, c2 := collapse(normed, 1), collapse(normed, 2)
	for _, root := range f.roots {
		if l.allow[root] {
			continue
		}
		hay := c1
		if hasDouble(root) {
			hay = c2
		}
		if strings.Contains(normed, root) || strings.Contains(hay, root) {
			return true
		}
	}
	return false
}

// CheckMessage returns whether the text has swears/slurs, and a censored copy.
func CheckMessage(content string, block, allow []string) (bool, string) {
	f := globalFilter()
	l := &lists{f: f, block: map[string]bool{}, allow: map[string]bool{}}
	for _, w := range block {
		if n := NormalizeToken(w); n != "" {
			l.block[n] = true
		}
	}
	for _, w := range allow {
		l.allow[NormalizeToken(w)] = true
	}

	cleaned := strings.Map(func(r rune) rune {
		if isZeroWidth(r) {
			return -1
		}
		return r
	}, content)
	parts := splitKeepSpaces(cleaned)
	norms := make([]string, len(parts))
	var words []int
	for i := 0; i < len(parts); i += 2 {
		norms[i] = NormalizeToken(parts[i])
		if parts[i] != "" {
			words = append(words, i)
		}
	}
	bad := make([]bool, len(parts))
	any := false

	// 1. single words
	for _, i := range words {
		if f.isBad(norms[i], l) {
			bad[i], any = true, true
		}
	}
	// 2. spaced-out letters: "f u c k"
	var run []int
	flush := func() {
		if len(run) >= 3 {
			var joined strings.Builder
			for _, i := range run {
				joined.WriteString(norms[i])
			}
			if f.isBad(joined.String(), l) {
				for _, i := range run {
					bad[i] = true
				}
				any = true
			}
		}
		run = run[:0]
	}
	for _, i := range words {
		if len(norms[i]) == 1 {
			run = append(run, i)
		} else {
			flush()
		}
	}
	flush()

	if !any {
		return false, content
	}
	var out strings.Builder
	for i, p := range parts {
		if bad[i] {
			out.WriteString(strings.Repeat(`\*`, max(utf8.RuneCountInString(p), 1)))
		} else {
			out.WriteString(p)
		}
	}
	return true, out.String()
}
