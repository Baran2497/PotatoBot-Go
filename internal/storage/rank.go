package storage

import (
	"encoding/json"
	"math"
	"strconv"
)

// Entry is one user's rank in one guild (same JSON shape the old bots stored).
type Entry struct {
	User         string  `json:"user"`
	UserTag      string  `json:"usertag"`
	XPCounter    float64 `json:"xpcounter"`
	Guild        string  `json:"guild"`
	Points       int64   `json:"points"`
	NeededPoints int64   `json:"neededpoints"`
	Level        int64   `json:"level"`
	OldMessage   string  `json:"oldmessage"`
}

// UnmarshalJSON accepts numbers stored as ints, floats or strings.
func (e *Entry) UnmarshalJSON(b []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	str := func(k string) string {
		switch v := raw[k].(type) {
		case string:
			return v
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
		return ""
	}
	num := func(k string, def float64) float64 {
		switch v := raw[k].(type) {
		case float64:
			return v
		case string:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return f
			}
		}
		return def
	}
	*e = Entry{
		User: str("user"), UserTag: str("usertag"), Guild: str("guild"), OldMessage: str("oldmessage"),
		XPCounter: num("xpcounter", 1), Points: int64(num("points", 0)), Level: int64(num("level", 1)),
	}
	e.Normalize()
	return nil
}

func NewEntry(guild, user uint64) *Entry {
	e := &Entry{User: strconv.FormatUint(user, 10), Guild: strconv.FormatUint(guild, 10), XPCounter: 1, Level: 1}
	e.Normalize()
	return e
}

// Needed is the points needed to go from `level` to `level+1`:
// 400, plus 100 every 4 levels (same curve as before).
func Needed(level int64) int64 { return 400 + 100*(level/4) }

func (e *Entry) Normalize() {
	e.Level = max(e.Level, 1)
	e.Points = max(e.Points, 0)
	if math.IsNaN(e.XPCounter) || math.IsInf(e.XPCounter, 0) || e.XPCounter < 0 {
		e.XPCounter = 1
	}
	e.NeededPoints = Needed(e.Level)
}

// AddPoints levels up as often as needed. Returns levels gained.
func (e *Entry) AddPoints(amount int64) int64 {
	e.Normalize()
	e.Points += amount
	var gained int64
	for e.Points >= Needed(e.Level) {
		e.Points -= Needed(e.Level)
		e.Level++
		gained++
	}
	e.Normalize()
	return gained
}

// RemovePoints levels down as needed (never below level 1 / 0 points). Returns levels lost.
func (e *Entry) RemovePoints(amount int64) int64 {
	e.Normalize()
	e.Points -= amount
	var lost int64
	for e.Points < 0 && e.Level > 1 {
		e.Level--
		e.Points += Needed(e.Level)
		lost++
	}
	e.Normalize()
	return lost
}

func (e *Entry) SetLevel(level int64) {
	e.Level, e.Points = level, 0
	e.Normalize()
}

// maxLevel keeps levels exact in JSON, which stores them as floating point.
const MaxLevel = 1 << 53

// ChangeLevel sets the level. Kept XP is capped to what fits in the new level,
// so the result is always exactly this level.
func (e *Entry) ChangeLevel(level int64, keepXP bool) {
	points := e.Points
	e.SetLevel(min(level, MaxLevel))
	if keepXP {
		e.Points = min(points, e.NeededPoints-1)
	}
	e.Normalize()
}

func (e *Entry) SetPoints(amount int64) {
	e.Points = 0
	e.AddPoints(amount)
}

func (e *Entry) Reset() {
	e.OldMessage = ""
	e.SetLevel(1)
}
