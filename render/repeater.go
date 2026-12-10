package render

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sync"

	customfont "github.com/anhtv-uwu/pocing/font"
	"golang.org/x/image/font"
)

// Burp Repeater's own chrome, above the Request/Response editors: the row of
// numbered Repeater tabs and the Send toolbar. Colours are Burp's own, taken
// from the shipped theme (burp/theme/LightTheme.json + BurpLaf.properties in
// the 2026.11.3 JAR): the lozenge tabs ride on ui.background.2 in
// ui.background.3 pills with a primary.core underline, Send is
// Button.primary (primary[2], white bold text; grey with dark text while
// disabled), Cancel and the gear are plain buttons (mono[3] on mono[4],
// white with mono[7] text while disabled) and Burp AI is Button.ai
// (tertiary[2]). Sizes are measured from retina captures of the real thing
// and are already at this canvas's 2x: 26px tabs (46px for one digit, 53px
// for two at 1x), 24px buttons (Send 65px, gear 24px, Cancel 84px, history
// groups 47px, Burp AI 104px). Tab labels are regular 13px; button labels
// are bold, which is what Button.font=bold in BurpLaf says. Light only for
// now; the colours live in one struct so DarkTheme.json can fill it later.
const (
	repTabRowH   = 94
	repToolbarH  = 88
	repChromeH   = repTabRowH + repToolbarH
	repMarginX   = 14
	repTabGapX   = 12
	repTabTop    = 20
	repTabH      = 52
	repTabMinW   = 92
	repTabRad    = 8
	repBtnTop    = repTabRowH + 20
	repBtnH      = 48
	repBtnRad    = 8
	repUnderline = 6
	repTabPt     = 13.0  // tab labels: regular, 13px at 1x
	repBoldPt    = 13.25 // button labels: bold, 13px at 1x
)

type repeaterPalette struct {
	bg, tabBg, tabHover, tabText               color.NRGBA
	accent, sendBg, sendHover, sendDisabledBg  color.NRGBA
	sendText, sendDisabledText                 color.NRGBA
	btnBg, btnBorder, btnText                  color.NRGBA // plain Button: gear, Cancel, history
	btnDisabledBg, btnDisabledText, chevronOff color.NRGBA
	border, aiBg, aiText, icon                 color.NRGBA
}

// LightTheme.json resolved: mono is the white swatch (1 #FFFFFF, 2 #FBFBFB,
// 3 #EEEEEE, 4 #DFDFDF, 5 #C9C9C9, 6 #B0AFAF, 7 #4B4B4B, 8 #2B2B2B),
// primary is orange (core #FF6633, 1 #AD5B28, 2 #DB612F), tertiary is
// purple (core #5B4FFF, 2 #4B44AE).
var repeaterLight = repeaterPalette{
	bg: rgb(0xfb, 0xfb, 0xfb), tabBg: rgb(0xee, 0xee, 0xee),
	tabHover: rgb(0xe6, 0xe6, 0xe6), tabText: rgb(0x2b, 0x2b, 0x2b),
	accent: rgb(0xff, 0x66, 0x33), sendBg: rgb(0xdb, 0x61, 0x2f),
	sendHover: rgb(0xad, 0x5b, 0x28), sendDisabledBg: rgb(0xdf, 0xdf, 0xdf),
	sendText: rgb(0xff, 0xff, 0xff), sendDisabledText: rgb(0x4b, 0x4b, 0x4b),
	btnBg: rgb(0xee, 0xee, 0xee), btnBorder: rgb(0xdf, 0xdf, 0xdf),
	btnText:       rgb(0x2b, 0x2b, 0x2b),
	btnDisabledBg: rgb(0xff, 0xff, 0xff), btnDisabledText: rgb(0x4b, 0x4b, 0x4b),
	chevronOff: rgb(0xa9, 0xa9, 0xa9),
	border:     rgb(0xdf, 0xdf, 0xdf), aiBg: rgb(0x4b, 0x44, 0xae),
	aiText: rgb(0xff, 0xff, 0xff), icon: rgb(0x2b, 0x2b, 0x2b),
}

// RepeaterState is one moment of the Repeater chrome. HoverTab and
// PressedTab are -1 when no tab is hovered or pressed; use
// NewRepeaterState so the zero value is never read as tab 0.
type RepeaterState struct {
	Tabs        []string
	Active      int
	HoverTab    int
	PressedTab  int
	HoverSend   bool
	PressedSend bool
	Sending     bool // a request is in flight: Send disables, Cancel enables
	HistoryBack bool // this tab has a sent request to step back to
}

// NewRepeaterState returns the idle state for the given active tab.
func NewRepeaterState(tabs []string, active int) RepeaterState {
	return RepeaterState{Tabs: tabs, Active: active, HoverTab: -1, PressedTab: -1}
}

// RepeaterGeom is where the clickable things are, in the composed image's
// coordinates. The video animator aims the cursor at these rectangles, so
// they must be the same ones the painter drew.
type RepeaterGeom struct {
	Height int
	Tabs   []image.Rectangle
	Plus   image.Rectangle
	Send   image.Rectangle
	Cancel image.Rectangle
}

var (
	repBoldOnce sync.Once
	repBoldVal  font.Face
	repBoldErr  error

	repTabOnce sync.Once
	repTabVal  font.Face
	repTabErr  error
)

// repeaterBoldFace is the face toolbar buttons carry: BurpLaf sets
// Button.font=bold, and the labels measure bold at about 13px.
func repeaterBoldFace() (font.Face, error) {
	repBoldOnce.Do(func() {
		repBoldVal, repBoldErr = customfont.LoadTTF(customfont.InterBoldTTF, repBoldPt, fontDPI, lightHinting)
	})
	return repBoldVal, repBoldErr
}

// repeaterTabFace is the regular face the numbered tabs carry: retina
// captures show 3px digit stems at 2x, which is regular weight, not bold.
func repeaterTabFace() (font.Face, error) {
	repTabOnce.Do(func() {
		repTabVal, repTabErr = customfont.LoadTTF(customfont.InterRegularTTF, repTabPt, fontDPI, lightHinting)
	})
	return repTabVal, repTabErr
}

// Gear's rectangle, kept beside Send and Cancel in the geometry so painter
// and tests agree on it.
func (g RepeaterGeom) gearRect() image.Rectangle {
	return image.Rect(g.Send.Max.X+12, repBtnTop, g.Send.Max.X+12+48, repBtnTop+repBtnH)
}

// RepeaterGeometry computes the chrome layout for a composed image width.
func RepeaterGeometry(tabs []string, width int) (RepeaterGeom, error) {
	bold, err := repeaterBoldFace()
	if err != nil {
		return RepeaterGeom{}, err
	}
	tabFace, err := repeaterTabFace()
	if err != nil {
		return RepeaterGeom{}, err
	}
	g := RepeaterGeom{Height: repChromeH}
	x := repMarginX
	for _, label := range tabs {
		w := max(repTabMinW, textWidth(tabFace, label)+78)
		g.Tabs = append(g.Tabs, image.Rect(x, repTabTop, x+w, repTabTop+repTabH))
		x += w + repTabGapX
	}
	// The plus sits one gap past the last tab; its own ink is 12px at 1x.
	g.Plus = image.Rect(x, repTabTop, x+40, repTabTop+repTabH)

	sendW := max(130, inkW(bold, "Send")+72)
	g.Send = image.Rect(repMarginX, repBtnTop, repMarginX+sendW, repBtnTop+repBtnH)
	cancelX := g.gearRect().Max.X + 12
	cancelW := max(168, inkW(bold, "Cancel")+84)
	g.Cancel = image.Rect(cancelX, repBtnTop, cancelX+cancelW, repBtnTop+repBtnH)
	_ = width
	return g, nil
}

// DrawRepeaterChrome paints the chrome into the top repChromeH pixels of img
// and returns the geometry it used.
func DrawRepeaterChrome(img *image.NRGBA, st RepeaterState) (RepeaterGeom, error) {
	bold, err := repeaterBoldFace()
	if err != nil {
		return RepeaterGeom{}, err
	}
	tabFace, err := repeaterTabFace()
	if err != nil {
		return RepeaterGeom{}, err
	}
	p := repeaterLight
	w := img.Bounds().Dx()
	g, err := RepeaterGeometry(st.Tabs, w)
	if err != nil {
		return RepeaterGeom{}, err
	}
	fillRect(img, image.Rect(0, 0, w, repChromeH), p.bg)

	for i, r := range g.Tabs {
		// Every tab wears the same grey, the active one included; what sets
		// it apart is the orange underline and the close cross.
		bg := p.tabBg
		switch {
		case i == st.PressedTab:
			bg = mix(p.tabBg, rgb(0, 0, 0), 0.10)
		case i == st.HoverTab:
			bg = p.tabHover
		}
		fillRoundRect(img, r, repTabRad, bg)
		cx := (r.Min.X + r.Max.X) / 2
		if i == st.Active {
			cx -= 22 // the label shifts left to leave the cross its room
		}
		// Labels sit 1px (1x) above the tab's middle in the capture.
		drawTextCentered(img, tabFace, st.Tabs[i], cx, (r.Min.Y+r.Max.Y)/2-2, p.tabText)
		if i == st.Active {
			u := image.Rect(r.Min.X+2, r.Max.Y-repUnderline, r.Max.X-2, r.Max.Y)
			fillRoundRect(img, u, 5, p.accent)
			kx, ky := float64(r.Max.X-25), float64((r.Min.Y+r.Max.Y)/2)
			strokeLine(img, kx-8, ky-8, kx+8, ky+8, 3, p.icon)
			strokeLine(img, kx-8, ky+8, kx+8, ky-8, 3, p.icon)
		}
	}
	// New-tab plus.
	pcx, pcy := float64((g.Plus.Min.X+g.Plus.Max.X)/2), float64((g.Plus.Min.Y+g.Plus.Max.Y)/2)
	strokeLine(img, pcx-12, pcy, pcx+12, pcy, 3.6, p.icon)
	strokeLine(img, pcx, pcy-12, pcx, pcy+12, 3.6, p.icon)
	fillRect(img, image.Rect(0, repTabRowH-2, w, repTabRowH), p.border)

	// Send is Button.primary: hover darkens it to primary[1], a press keeps
	// the same face (pressedBackground = background in BurpLaf), and while
	// a request is in flight it disables to mono[4] grey on mono[7] text.
	sendBg, sendFg := p.sendBg, p.sendText
	switch {
	case st.Sending:
		sendBg, sendFg = p.sendDisabledBg, p.sendDisabledText
	case st.HoverSend && !st.PressedSend:
		sendBg = p.sendHover
	}
	fillRoundRect(img, g.Send, repBtnRad, sendBg)
	drawTextCentered(img, bold, "Send", (g.Send.Min.X+g.Send.Max.X)/2, (g.Send.Min.Y+g.Send.Max.Y)/2, sendFg)

	// The settings gear rides on its own plain button, as a solid cog.
	gear := g.gearRect()
	fillRoundRect(img, gear, repBtnRad, p.btnBorder)
	fillRoundRect(img, gear.Inset(2), repBtnRad-2, p.btnBg)
	drawGearFilledR(img, float64((gear.Min.X+gear.Max.X)/2), float64(repBtnTop+repBtnH/2), 14, p.btnText)

	// Cancel is a plain button disabled until a request is in flight:
	// white on mono[7] text at rest, mono[3] grey on body text while live.
	cancelBg, cancelFg := p.btnDisabledBg, p.btnDisabledText
	if st.Sending {
		cancelBg, cancelFg = p.btnBg, p.btnText
	}
	fillRoundRect(img, g.Cancel, repBtnRad, p.btnBorder)
	fillRoundRect(img, g.Cancel.Inset(2), repBtnRad-2, cancelBg)
	drawTextCentered(img, bold, "Cancel", (g.Cancel.Min.X+g.Cancel.Max.X)/2, (g.Cancel.Min.Y+g.Cancel.Max.Y)/2, cancelFg)

	// History back/forward: a chevron segment joined to a dropdown segment
	// by one shared outline, twice. Back wakes once this tab has sent a
	// request; forward only wakes after stepping back, which never happens
	// in this performance.
	x := g.Cancel.Max.X + 12
	for gi, dir := range []float64{1, -1} { // back first, then forward
		enabled := gi == 0 && st.HistoryBack
		grpBg, chev := p.btnDisabledBg, p.chevronOff
		if enabled {
			grpBg, chev = p.btnBg, p.btnText
		}
		grp := image.Rect(x, repBtnTop, x+94, repBtnTop+repBtnH)
		fillRoundRect(img, grp, repBtnRad, p.btnBorder)
		fillRoundRect(img, grp.Inset(2), repBtnRad-2, grpBg)
		fillRect(img, image.Rect(x+59, repBtnTop, x+61, repBtnTop+repBtnH), p.border)
		cx, cy := float64(x+30), float64(repBtnTop+repBtnH/2)
		strokeLine(img, cx+dir*6, cy-11, cx-dir*6, cy, 3.2, chev)
		strokeLine(img, cx-dir*6, cy, cx+dir*6, cy+11, 3.2, chev)
		dcx, dcy := float64(x+77), cy
		strokeLine(img, dcx-7, dcy-4, dcx, dcy+5, 2.8, chev)
		strokeLine(img, dcx, dcy+5, dcx+7, dcy-4, 2.8, chev)
		x += 94 + 12
	}

	// A hairline stands between the history groups and Burp AI.
	sepX := x - 12 + 18
	fillRect(img, image.Rect(sepX, repBtnTop+4, sepX+2, repBtnTop+repBtnH-4), p.border)

	aiX := sepX + 18
	ai := image.Rect(aiX, repBtnTop, aiX+max(208, inkW(bold, "Burp AI")+118), repBtnTop+repBtnH)
	fillRoundRect(img, ai, repBtnRad, p.aiBg)
	cy := float64(repBtnTop + repBtnH/2)
	drawSparkle(img, float64(ai.Min.X+36), cy+3, 13, p.aiText)
	drawSparkle(img, float64(ai.Min.X+58), cy-12, 7, p.aiText)
	drawSparkle(img, float64(ai.Min.X+47), cy-17, 4, p.aiText)
	drawTextCentered(img, bold, "Burp AI", (ai.Min.X+ai.Max.X)/2+30, (ai.Min.Y+ai.Max.Y)/2, p.aiText)

	fillRect(img, image.Rect(0, repChromeH-2, w, repChromeH), p.border)
	return g, nil
}

// drawSparkle is the four-point star on Burp's AI button.
func drawSparkle(img *image.NRGBA, cx, cy, r float64, c color.NRGBA) {
	var pts [][2]float64
	for k := 0; k < 8; k++ {
		rad := r
		if k%2 == 1 {
			rad = r * 0.32
		}
		a := float64(k)*math.Pi/4 - math.Pi/2
		// Taller than wide, like Burp's sparkle.
		pts = append(pts, [2]float64{cx + rad*0.85*math.Cos(a), cy + rad*1.1*math.Sin(a)})
	}
	fillPoly(img, pts, c)
}

// fillPoly paints a polygon antialiased by 4x4 sampling.
func fillPoly(img *image.NRGBA, pts [][2]float64, c color.NRGBA) {
	minX, minY, maxX, maxY := pts[0][0], pts[0][1], pts[0][0], pts[0][1]
	for _, p := range pts {
		minX, minY = math.Min(minX, p[0]), math.Min(minY, p[1])
		maxX, maxY = math.Max(maxX, p[0]), math.Max(maxY, p[1])
	}
	inside := func(px, py float64) bool {
		in := false
		for i := 0; i < len(pts); i++ {
			j := (i + 1) % len(pts)
			xi, yi := pts[i][0], pts[i][1]
			xj, yj := pts[j][0], pts[j][1]
			if (yi > py) != (yj > py) && px < (xj-xi)*(py-yi)/(yj-yi)+xi {
				in = !in
			}
		}
		return in
	}
	for y := int(math.Floor(minY)); y <= int(math.Ceil(maxY)); y++ {
		for x := int(math.Floor(minX)); x <= int(math.Ceil(maxX)); x++ {
			hits := 0
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					if inside(float64(x)+(float64(sx)+0.5)/4, float64(y)+(float64(sy)+0.5)/4) {
						hits++
					}
				}
			}
			if hits > 0 && image.Pt(x, y).In(img.Rect) {
				img.SetNRGBA(x, y, mix(img.NRGBAAt(x, y), c, float64(hits)/16))
			}
		}
	}
}

// ComposeRepeater places HTTP panels under the Repeater chrome.
func ComposeRepeater(panels *image.NRGBA, st RepeaterState) (*image.NRGBA, RepeaterGeom, error) {
	b := panels.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), repChromeH+b.Dy()))
	draw.Draw(out, image.Rect(0, repChromeH, b.Dx(), repChromeH+b.Dy()), panels, b.Min, draw.Src)
	g, err := DrawRepeaterChrome(out, st)
	if err != nil {
		return nil, RepeaterGeom{}, err
	}
	return out, g, nil
}
