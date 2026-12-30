package ranking

// Rank card and level-up images (934×282 PNG).

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/fogleman/gg"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

const cardW, cardH = 934, 282

//go:embed fonts/Manrope-Bold.ttf
var fontBoldTTF []byte

//go:embed fonts/Manrope-Regular.ttf
var fontRegularTTF []byte

var (
	fontBold, fontRegular = mustFont(fontBoldTTF), mustFont(fontRegularTTF)

	cardMu    sync.Mutex // one card at a time: a font face can't be used by two at once
	faceCache = map[faceKey]font.Face{}
)

type faceKey struct {
	bold bool
	size float64
}

func mustFont(ttf []byte) *opentype.Font {
	f, err := opentype.Parse(ttf)
	if err != nil {
		panic(err)
	}
	return f
}

// face: the caller holds cardMu, also while using the face.
func face(bold bool, size float64) font.Face {
	k := faceKey{bold, size}
	if f, ok := faceCache[k]; ok {
		return f
	}
	src := fontRegular
	if bold {
		src = fontBold
	}
	f, _ := opentype.NewFace(src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	faceCache[k] = f
	return f
}

// renderable drops characters the font doesn't have (emoji etc.), instead of drawing boxes.
func renderable(s string) string {
	var buf sfnt.Buffer
	return strings.Map(func(r rune) rune {
		if r == ' ' {
			return r
		}
		if i, err := fontBold.GlyphIndex(&buf, r); err != nil || i == 0 {
			return -1
		}
		return r
	}, s)
}

func setHex(dc *gg.Context, c int, alpha float64) {
	dc.SetRGBA255(c>>16&0xff, c>>8&0xff, c&0xff, int(alpha*255))
}

// Abbrev: 1234 -> "1.2K", 158389682968204 -> "158.4T"
func Abbrev(n int64) string {
	units := []string{"", "K", "M", "B", "T", "Q"}
	v, u := float64(n), 0
	for math.Abs(v) >= 1000 && u < len(units)-1 {
		v /= 1000
		u++
	}
	if u == 0 {
		return strconv.FormatInt(n, 10)
	}
	s := strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0")
	return s + units[u]
}

func textW(dc *gg.Context, bold bool, size float64, s string) float64 {
	dc.SetFontFace(face(bold, size))
	w, _ := dc.MeasureString(s)
	return w
}

// draw text with its baseline at y; returns the width.
func drawText(dc *gg.Context, bold bool, size, x, y float64, color int, alpha float64, s string) float64 {
	dc.SetFontFace(face(bold, size))
	setHex(dc, color, alpha)
	dc.DrawString(s, x, y)
	w, _ := dc.MeasureString(s)
	return w
}

func fit(dc *gg.Context, bold bool, size float64, s string, maxW float64) string {
	if textW(dc, bold, size, s) <= maxW {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && textW(dc, bold, size, string(r)+"...") > maxW {
		r = r[:len(r)-1]
	}
	return string(r) + "..."
}

func background() *gg.Context {
	dc := gg.NewContext(cardW, cardH)
	dc.SetRGB255(0x23, 0x27, 0x2a)
	dc.Clear()
	dc.DrawRoundedRectangle(20, 36, 894, 210, 16)
	dc.SetRGBA(0, 0, 0, 0.5)
	dc.Fill()
	return dc
}

func drawAvatar(dc *gg.Context, pngBytes []byte, ring int) {
	const cx, cy, r = 125.0, 141.0, 80.0
	var img image.Image
	if len(pngBytes) > 0 {
		img, _, _ = image.Decode(bytes.NewReader(pngBytes))
	}
	if img != nil {
		scaled := image.NewRGBA(image.Rect(0, 0, 2*r, 2*r))
		draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, img.Bounds(), draw.Over, nil)
		dc.DrawCircle(cx, cy, r)
		dc.Clip()
		dc.DrawImage(scaled, int(cx-r), int(cy-r))
		dc.ResetClip()
	} else {
		dc.DrawCircle(cx, cy, r)
		setHex(dc, 0x5865f2, 1)
		dc.Fill()
	}
	dc.DrawCircle(cx, cy, r+3)
	dc.SetLineWidth(6)
	setHex(dc, ring, 1)
	dc.Stroke()
}

// "300 / 1.4K XP" right-aligned above the bar. Returns its width.
func drawXP(dc *gg.Context, points, needed int64) float64 {
	cur, req := Abbrev(points), fmt.Sprintf(" / %s XP", Abbrev(needed))
	reqW, curW := textW(dc, false, 24, req), textW(dc, true, 24, cur)
	drawText(dc, false, 24, 893-reqW, 168, 0xffffff, 0.6, req)
	drawText(dc, true, 24, 893-reqW-curW, 168, 0xffffff, 1, cur)
	return reqW + curW
}

func drawBar(dc *gg.Context, points, needed int64, color int) {
	const bx, by, bw, bh = 257.0, 183.0, 636.0, 36.0
	dc.DrawRoundedRectangle(bx, by, bw, bh, bh/2)
	setHex(dc, 0x484b4e, 1)
	dc.Fill()
	ratio := 0.0
	if needed > 0 {
		ratio = math.Min(math.Max(float64(points)/float64(needed), 0), 1)
	}
	fw := bw * ratio
	if fw >= 1 {
		dc.DrawRectangle(bx, by, fw, bh)
		dc.Clip()
		dc.DrawRoundedRectangle(bx, by, math.Max(fw, bh), bh, bh/2)
		setHex(dc, color, 1)
		dc.Fill()
		dc.ResetClip()
	}
}

func encodePNG(dc *gg.Context) ([]byte, error) {
	var buf bytes.Buffer
	err := png.Encode(&buf, dc.Image())
	return buf.Bytes(), err
}

type CardData struct {
	Name, Discriminator   string
	Avatar                []byte
	Rank                  int
	Level, Points, Needed int64
	Color                 int
}

// RenderRankCard: avatar, name, rank, level, XP and progress bar.
func RenderRankCard(d CardData) ([]byte, error) {
	cardMu.Lock()
	defer cardMu.Unlock()
	dc := background()
	drawAvatar(dc, d.Avatar, 0x43b581)

	x := 880.0
	for _, lv := range [][2]string{{"LEVEL", Abbrev(d.Level)}, {"RANK", fmt.Sprintf("#%d", d.Rank)}} {
		x -= textW(dc, true, 48, lv[1])
		drawText(dc, true, 48, x, 98, d.Color, 1, lv[1])
		x -= textW(dc, false, 22, lv[0]) + 8
		drawText(dc, false, 22, x, 98, d.Color, 1, lv[0])
		x -= 28
	}

	xpW := drawXP(dc, d.Points, d.Needed)
	discW := 0.0
	if d.Discriminator != "" {
		discW = textW(dc, false, 24, d.Discriminator) + 6
	}
	name := fit(dc, true, 36, renderable(d.Name), 893-xpW-272-30-discW)
	nw := drawText(dc, true, 36, 272, 168, 0xffffff, 1, name)
	if d.Discriminator != "" {
		drawText(dc, false, 24, 272+nw+6, 168, 0xffffff, 0.4, d.Discriminator)
	}
	drawBar(dc, d.Points, d.Needed, d.Color)
	return encodePNG(dc)
}

type LevelUpData struct {
	Name                            string
	Avatar                          []byte
	OldLevel, Level, Points, Needed int64
	Color                           int
}

// RenderLevelUp: "LEVEL UP!", the new level in a badge, XP and progress bar.
func RenderLevelUp(d LevelUpData) ([]byte, error) {
	cardMu.Lock()
	defer cardMu.Unlock()
	dc := background()
	drawAvatar(dc, d.Avatar, d.Color)

	const bx, by, br = 838.0, 104.0, 52.0
	dc.DrawCircle(bx, by, br)
	setHex(dc, d.Color, 1)
	dc.Fill()
	lvl := Abbrev(d.Level)
	size := 44.0
	for textW(dc, true, size, lvl) > br*1.6 && size > 18 {
		size -= 2
	}
	drawText(dc, true, size, bx-textW(dc, true, size, lvl)/2, by+size*0.36, 0xffffff, 1, lvl)
	drawText(dc, false, 14, bx-textW(dc, false, 14, "LEVEL")/2, by-size*0.55, 0xffffff, 0.85, "LEVEL")

	drawText(dc, true, 54, 272, 102, d.Color, 1, "LEVEL UP!")
	detail := fmt.Sprintf("Level %s → %s", Abbrev(d.OldLevel), lvl)
	if gained := d.Level - d.OldLevel; gained > 1 {
		detail += fmt.Sprintf(" (+%d)", gained)
	}
	detail = renderable(detail)

	xpW := drawXP(dc, d.Points, d.Needed)
	maxW := 893 - xpW - 272 - 24
	name := fit(dc, true, 30, renderable(d.Name), maxW*0.55)
	nw := drawText(dc, true, 30, 272, 168, 0xffffff, 1, name)
	drawText(dc, false, 22, 272+nw+14, 168, 0xffffff, 0.6, fit(dc, false, 22, detail, maxW-nw-14))

	drawBar(dc, d.Points, d.Needed, d.Color)
	return encodePNG(dc)
}
