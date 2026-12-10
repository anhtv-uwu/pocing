package video

import (
	"image"
	"image/draw"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/anhtv-uwu/pocing/render"
)

// The animator plays scenes at a fixed tick rate. Still panels are composed
// with the Repeater chrome once per visible state (hover, pressed, sending)
// and cached at output size; only the cursor and ripple are drawn per tick,
// on one reused buffer the encoder consumes synchronously. Burp shows no
// spinner while a Repeater request is in flight, so none is drawn: the wait
// reads from Send dimming and Cancel coming alive, as it does for real.

type point struct{ x, y float64 }

type frameCtx struct {
	scene, active int
	pressedTab    int
	pressedSend   bool
	sending       bool
	historyBack   bool
	cursorPressed bool
}

func baseCtx(scene, active int) frameCtx {
	return frameCtx{scene: scene, active: active, pressedTab: -1}
}

type variantKey struct {
	scene, active, hoverTab, pressedTab int
	hoverSend, pressedSend, sending     bool
	historyBack                         bool
}

type animator struct {
	enc    Encoder
	cfg    Config
	rnd    *rand.Rand
	tabs   []string
	scenes *sceneSet
	layout videoLayout
	specs  []stepLines

	buf      *image.NRGBA
	variants map[variantKey]*image.NRGBA
	cursor   point
	drift    point // a held hand's slow wander around where it rests
	walk     point // smoothed noise carried along a moving stroke
	elapsed  time.Duration
	frames   int
	err      error

	rippleAt time.Duration
	ripplePt point
	hasRippl bool
}

func newAnimator(enc Encoder, cfg Config, rnd *rand.Rand, tabs []string, scenes *sceneSet, layout videoLayout, specs []stepLines) *animator {
	a := &animator{
		enc: enc, cfg: cfg, rnd: rnd, tabs: tabs, scenes: scenes, layout: layout, specs: specs,
		buf:      image.NewNRGBA(image.Rect(0, 0, layout.outW, layout.outH)),
		variants: map[variantKey]*image.NRGBA{},
	}
	panelH := float64(layout.outH - layout.chromeH)
	a.cursor = point{
		x: float64(layout.outW)*0.30 + rnd.Float64()*60,
		y: float64(layout.chromeH) + panelH*(0.4+rnd.Float64()*0.2),
	}
	return a
}

func (a *animator) frameDur() time.Duration {
	return time.Second / time.Duration(a.cfg.FPS)
}

// framesFor converts story milliseconds (real-time pacing) into ticks.
func (a *animator) framesFor(ms float64) int {
	n := int(math.Round(ms / a.cfg.Speed / (1000.0 / float64(a.cfg.FPS))))
	return max(n, 1)
}

func (a *animator) between(minMs, maxMs float64) float64 {
	return minMs + a.rnd.Float64()*(maxMs-minMs)
}

func (a *animator) variant(ctx frameCtx) *image.NRGBA {
	if a.err != nil {
		return a.buf
	}
	key := variantKey{scene: ctx.scene, active: ctx.active, hoverTab: -1, pressedTab: ctx.pressedTab,
		pressedSend: ctx.pressedSend, sending: ctx.sending, historyBack: ctx.historyBack}
	pt := image.Pt(int(a.cursor.x), int(a.cursor.y))
	for i, r := range a.layout.geom.Tabs {
		if pt.In(r) {
			key.hoverTab = i
		}
	}
	key.hoverSend = pt.In(a.layout.geom.Send)
	if v, ok := a.variants[key]; ok {
		return v
	}
	st := render.NewRepeaterState(a.tabs, ctx.active)
	st.HoverTab, st.PressedTab = key.hoverTab, key.pressedTab
	st.HoverSend, st.PressedSend, st.Sending = key.hoverSend, key.pressedSend, key.sending
	st.HistoryBack = key.historyBack
	full, _, err := render.ComposeRepeater(a.scenes.panels[ctx.scene], st)
	if err != nil {
		a.err = err
		return a.buf
	}
	v := scaleImage(full, a.layout.outW, a.layout.outH)
	a.variants[key] = v
	return v
}

func (a *animator) frame(ctx frameCtx) {
	if a.err != nil {
		return
	}
	draw.Draw(a.buf, a.buf.Rect, a.variant(ctx), image.Point{}, draw.Src)
	if a.err != nil {
		return
	}
	if a.cfg.ClickRipple && a.hasRippl {
		age := (a.elapsed - a.rippleAt).Seconds()
		if age >= 0 && age < 0.38 {
			drawRipple(a.buf, a.ripplePt.x, a.ripplePt.y, 5+30*age/0.38, 0.75*(1-age/0.38))
		}
	}
	drawCursor(a.buf, a.cursor.x, a.cursor.y, max(12, 30*a.cfg.Scale), ctx.cursorPressed)
	if err := a.enc.AddFrame(a.buf); err != nil {
		a.err = err
		return
	}
	a.frames++
	a.elapsed += a.frameDur()
}

// driftStep moves the resting cursor one tick of its slow wander around
// anchor. A held hand is never pixel-still.
func (a *animator) driftStep(anchor point) {
	a.drift.x = clampF(a.drift.x*0.90+(a.rnd.Float64()-0.5)*0.55, -2.2, 2.2)
	a.drift.y = clampF(a.drift.y*0.90+(a.rnd.Float64()-0.5)*0.45, -1.8, 1.8)
	a.cursor = point{anchor.x + a.drift.x, anchor.y + a.drift.y}
}

// hold rests the cursor for ms, drifting around where it settled.
func (a *animator) hold(ctx frameCtx, ms float64) {
	anchor := a.cursor
	for i, n := 0, a.framesFor(ms); i < n; i++ {
		a.driftStep(anchor)
		a.frame(ctx)
	}
	a.cursor = anchor
}

func clampF(v, lo, hi float64) float64 { return max(lo, min(hi, v)) }

// scrollLines wheels one panel from view-start line from to line to over
// ms, easing in and out the way a scroll wheel gathers and sheds speed.
// Start lines are quantised so a long pass renders a bounded number of
// stills; the ticks between stills simply repeat the current view while
// the cursor drifts. It returns the scene showing the destination.
func (a *animator) scrollLines(ctx frameCtx, sceneAt func(start int) (int, error), from, to int, ms float64) int {
	if from == to || a.err != nil {
		id, err := sceneAt(from)
		if err != nil {
			a.err = err
		}
		return id
	}
	anchor := a.cursor
	dist := math.Abs(float64(to - from))
	q := max(1, int(math.Ceil(dist/20)))
	n := a.framesFor(ms)
	last := ctx.scene
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		s := t - math.Sin(2*math.Pi*t)/(2*math.Pi) // smooth accel, smooth stop
		off := int(math.Round(float64(to-from)*s/float64(q))) * q
		start := from + off
		if (to > from && start > to) || (to < from && start < to) {
			start = to
		}
		id, err := sceneAt(start)
		if err != nil {
			a.err = err
			return last
		}
		last = id
		c := ctx
		c.scene = id
		a.driftStep(anchor)
		a.frame(c)
	}
	a.cursor = anchor
	return last
}

// scrollTarget decides how far a reading scroll travels: to the end of a
// message that is merely long, partway into a very long one, and sometimes
// — for a very long one — not at all.
func (a *animator) scrollTarget(totalRows, lastLine, start int) (int, bool) {
	const veryLong = 170 // wrapped rows
	if totalRows <= a.scenes.maxRows || a.cfg.NoScroll || a.scenes.maxRows <= 0 {
		return start, false
	}
	switch {
	case totalRows <= veryLong:
		return lastLine, true
	case a.rnd.Float64() < 0.4:
		return start, false
	default:
		return min(start+int(a.between(35, 85)), lastLine), true
	}
}

// scrollDur is how long wheeling dist lines takes at this step's pace.
func (a *animator) scrollDur(dist int, pace float64) float64 {
	linesPerSec := a.between(30, 65) / pace
	return clampF(float64(dist)/linesPerSec*1000, 400, 4200)
}

// lastLogicalLine is the last line a scroll can aim at: the end of the
// chosen line range when one is set, else the end of the message.
func lastLogicalLine(text string, spec []int) int {
	last := 0
	for _, n := range spec {
		last = max(last, n)
	}
	if last > 0 {
		return last
	}
	return strings.Count(text, "\n") + 1
}

func (a *animator) clickMark() {
	a.rippleAt, a.ripplePt, a.hasRippl = a.elapsed, a.cursor, true
}

// moveTo takes the cursor to target the way a hand does: one fast ballistic
// stroke that lands a few pixels off — short, long or sideways — then, when
// the landing matters (a tab, the Send button), a brief pause and a short
// corrective stroke onto the point itself. A single smooth glide onto the
// exact pixel is the one thing no hand produces, and viewers spot it.
func (a *animator) moveTo(ctx frameCtx, target point, ms float64, precise bool) {
	from := a.cursor
	dx, dy := target.x-from.x, target.y-from.y
	dist := math.Hypot(dx, dy)
	if dist < 2 {
		return
	}
	ux, uy := dx/dist, dy/dist
	px, py := -uy, ux

	landing := target
	if precise && dist > 40 {
		along := a.rnd.NormFloat64() * min(4+dist*0.02, 14)
		lateral := a.rnd.NormFloat64() * min(2.5+dist*0.01, 8)
		landing = point{target.x + ux*along + px*lateral, target.y + uy*along + py*lateral}
	}
	if landing == target || math.Hypot(landing.x-target.x, landing.y-target.y) < 2.5 {
		a.stroke(ctx, from, target, ms)
		return
	}
	a.stroke(ctx, from, landing, ms*0.78)
	a.hold(ctx, a.between(25, 160)) // the eye checks, the hand corrects
	a.stroke(ctx, landing, target, max(ms*0.34, 90))
}

// stroke is one burst of movement. Its speed follows a skewed bell — quick
// to peak, longer settling tail — integrated from a beta curve, and its
// path bows a little to one side under low-frequency noise and a smoothed
// random walk, all tapering to nothing at both ends.
func (a *animator) stroke(ctx frameCtx, from, to point, ms float64) {
	dx, dy := to.x-from.x, to.y-from.y
	dist := math.Hypot(dx, dy)
	if dist < 0.5 {
		return
	}
	px, py := -dy/dist, dx/dist
	bow := (a.rnd.Float64()*2 - 1) * dist * 0.12
	amp := 0.4 + a.rnd.Float64()*1.4
	f1, f2 := 1+a.rnd.Float64()*1.5, 2.5+a.rnd.Float64()*2.5
	p1, p2 := a.rnd.Float64()*2*math.Pi, a.rnd.Float64()*2*math.Pi
	alpha := 1.6 + a.rnd.Float64()*1.2
	beta := 2.2 + a.rnd.Float64()*1.8

	n := a.framesFor(ms)
	weights := make([]float64, n)
	total := 0.0
	for i := range weights {
		u := (float64(i) + 0.5) / float64(n)
		weights[i] = math.Pow(u, alpha-1) * math.Pow(1-u, beta-1)
		total += weights[i]
	}
	done := 0.0
	for i := 0; i < n; i++ {
		done += weights[i] / total
		s := min(done, 1)
		taper := math.Sin(math.Pi * s)
		dev := bow*taper + amp*taper*(math.Sin(2*math.Pi*f1*s+p1)+0.6*math.Sin(2*math.Pi*f2*s+p2))
		a.walk.x = a.walk.x*0.8 + (a.rnd.Float64()-0.5)*0.7
		a.walk.y = a.walk.y*0.8 + (a.rnd.Float64()-0.5)*0.7
		a.cursor = point{
			x: from.x + dx*s + px*dev + a.walk.x*taper,
			y: from.y + dy*s + py*dev + a.walk.y*taper,
		}
		a.frame(ctx)
	}
	a.cursor = to
}

// moveDur is how long a hand takes over this distance, by Fitts's law: the
// time grows with the log of distance over target width, which is why a
// far small button takes disproportionately longer than a near panel.
func (a *animator) moveDur(target point, width float64) float64 {
	dist := math.Hypot(target.x-a.cursor.x, target.y-a.cursor.y)
	id := math.Log2(dist/max(width, 8) + 1)
	return clampF(70+130*id, 180, 1150) * (0.75 + a.rnd.Float64()*0.7)
}

// rectPoint is where in a button the click lands: clustered around the
// middle like real aim, never on the very edge.
func (a *animator) rectPoint(r image.Rectangle, xFrac float64) point {
	cx := float64(r.Min.X) + float64(r.Dx())*xFrac
	cy := float64(r.Min.Y) + float64(r.Dy())*0.5
	return point{
		x: clampF(cx+a.rnd.NormFloat64()*float64(r.Dx())*0.13, float64(r.Min.X)+5, float64(r.Max.X)-5),
		y: clampF(cy+a.rnd.NormFloat64()*float64(r.Dy())*0.16, float64(r.Min.Y)+4, float64(r.Max.Y)-4),
	}
}

func (a *animator) panelPoint(x0, x1, y0, y1 float64) point {
	panelH := float64(a.layout.outH - a.layout.chromeH)
	return point{
		x: float64(a.layout.outW) * (x0 + a.rnd.Float64()*(x1-x0)),
		y: float64(a.layout.chromeH) + panelH*(y0+a.rnd.Float64()*(y1-y0)),
	}
}

// networkDelay draws this step's wait. Real waits cluster low with a long
// tail, so the draw is skewed instead of uniform; a step may pin its own.
func (a *animator) networkDelay(s Step) float64 {
	if s.DelayMs > 0 {
		return float64(s.DelayMs) * (0.9 + a.rnd.Float64()*0.2)
	}
	lo := float64(a.cfg.MinDelay.Milliseconds())
	hi := float64(a.cfg.MaxDelay.Milliseconds())
	return lo + (hi-lo)*math.Pow(a.rnd.Float64(), 1.6)
}

func (a *animator) play(steps []Step, layout videoLayout) (Stats, error) {
	set := a.scenes
	var stats Stats
	a.hold(baseCtx(set.pre[0], 0), a.between(350, 1100))

	for i, step := range steps {
		progress(a.cfg, "step "+itoa(i+1)+"/"+itoa(len(steps))+": tab "+a.tabs[i])
		prevScene, prevActive := set.pre[0], 0
		if i > 0 {
			prevScene, prevActive = set.final[i-1], i-1
		}
		prev := baseCtx(prevScene, prevActive)
		prev.historyBack = i > 0 // the tab on screen has already sent once

		// Nobody works at one metronome pace: each tab gets its own hand
		// speed, and sometimes the hand flicks or dawdles far more.
		pace := 0.65 + a.rnd.Float64()*0.9

		tabPt := a.rectPoint(layout.geom.Tabs[i], 0.42)
		a.moveTo(prev, tabPt, a.moveDur(tabPt, float64(layout.geom.Tabs[i].Dy()))*pace, true)
		a.hold(prev, a.between(60, 430)) // hover, deciding
		press := prev
		press.pressedTab, press.cursorPressed = i, true
		a.hold(press, a.between(90, 260))
		a.clickMark()

		cur := baseCtx(set.pre[i], i)
		a.hold(cur, a.between(150, 900)) // the new tab's request lands
		if i > 0 {
			// The previous tab will never be shown again: free its
			// stills and every composed variant (this step's one
			// variant so far is recomposed once, which is cheap).
			set.releaseStep(i - 1)
			a.variants = map[variantKey]*image.NRGBA{}
		}

		// A long request gets read the way people read it: wheel down
		// through it (to the end, or partway into a very long one),
		// pause there, then wheel back up before sending.
		reqStart := max(step.ScrollR, 1)
		scrolledReq := false
		if target, ok := a.scrollTarget(set.reqRows[i], lastLogicalLine(step.Request, a.specs[i].reqLines), reqStart); ok && target > reqStart {
			look := a.panelPoint(0.14, 0.34, 0.35, 0.55)
			a.moveTo(cur, look, a.moveDur(look, 90)*pace, false)
			a.hold(cur, a.between(150, 450))
			at := func(s int) (int, error) { return set.scrollScene(i, false, s, 0) }
			downMs := a.scrollDur(target-reqStart, pace)
			bottom := a.scrollLines(cur, at, reqStart, target, downMs)
			atBottom := cur
			atBottom.scene = bottom
			a.hold(atBottom, a.between(280, 850))
			a.scrollLines(atBottom, at, target, reqStart, downMs*a.between(0.55, 0.85))
			scrolledReq = true
		}
		if !scrolledReq && a.rnd.Float64() < 0.55 {
			// Reading the request: a few short stops lower down the text,
			// sometimes just the one glance.
			stops := 1 + a.rnd.Intn(3)
			y := 0.28 + a.rnd.Float64()*0.12
			for s := 0; s < stops; s++ {
				look := a.panelPoint(0.08, 0.38, y, y+0.08)
				a.moveTo(cur, look, a.moveDur(look, 90)*pace, false)
				a.hold(cur, a.between(180, 750))
				y = min(y+0.10+a.rnd.Float64()*0.14, 0.75)
			}
		}

		sendPt := a.rectPoint(layout.geom.Send, 0.5)
		a.moveTo(cur, sendPt, a.moveDur(sendPt, float64(layout.geom.Send.Dy()))*pace, true)
		a.hold(cur, a.between(50, 380))
		pressSend := cur
		pressSend.pressedSend, pressSend.cursorPressed = true, true
		a.hold(pressSend, a.between(90, 260))
		a.clickMark()

		// In flight, Burp only dims Send and wakes Cancel; the response
		// then replaces the empty pane in one go when it lands.
		sending := cur
		sending.sending = true
		delay := a.networkDelay(step)
		stats.Delays = append(stats.Delays, time.Duration(delay/a.cfg.Speed)*time.Millisecond)
		// While waiting, a hand does one of several things: drifts toward
		// where the answer will land, rests where it clicked, or wanders
		// back over the request it just sent.
		switch r := a.rnd.Float64(); {
		case r < 0.55:
			drift := a.panelPoint(0.56, 0.82, 0.28, 0.58)
			driftMs := min(a.between(380, 800), delay*0.6)
			a.moveTo(sending, drift, driftMs, false)
			if rest := delay - driftMs; rest > 40 {
				a.hold(sending, rest)
			}
		case r < 0.8:
			a.hold(sending, delay)
		default:
			look := a.panelPoint(0.10, 0.34, 0.30, 0.55)
			moveMs := min(a.between(350, 700), delay*0.6)
			a.moveTo(sending, look, moveMs, false)
			if rest := delay - moveMs; rest > 40 {
				a.hold(sending, rest)
			}
		}

		final := baseCtx(set.final[i], i)
		final.historyBack = true
		// A long response is read by wheeling down it like the request;
		// a short one just gets looked over where it landed.
		resStart := max(step.ScrollS, 1)
		scrolledRes := false
		if target, ok := a.scrollTarget(set.resRows[i], lastLogicalLine(step.Response, a.specs[i].resLines), resStart); ok && target > resStart {
			// The wheel only turns over the panel it scrolls, so the hand
			// has to be in the response before the view starts moving.
			if a.cursor.x < float64(layout.outW)*0.52 {
				pt := a.panelPoint(0.60, 0.78, 0.32, 0.50)
				a.moveTo(final, pt, a.moveDur(pt, 90)*pace, false)
			}
			a.hold(final, a.between(250, 650)) // first glance at the top
			at := func(s int) (int, error) { return set.scrollScene(i, true, step.ScrollR, s) }
			downMs := a.scrollDur(target-resStart, pace)
			bottom := a.scrollLines(final, at, resStart, target, downMs)
			atBottom := final
			atBottom.scene = bottom
			a.hold(atBottom, a.between(350, 1000))
			a.scrollLines(atBottom, at, target, resStart, downMs*a.between(0.55, 0.85))
			a.hold(final, a.between(200, 500))
			scrolledRes = true
		}
		if !scrolledRes {
			// Reading time grows with the response, and the eyes work
			// across and down it in a few short hops rather than one glide.
			lines := strings.Count(step.Response, "\n") + 1
			readMs := min(650+float64(lines)*30, 3200) * (0.7 + a.rnd.Float64()*0.7)
			hops := 2 + a.rnd.Intn(3)
			y := 0.30 + a.rnd.Float64()*0.10
			for h := 0; h < hops; h++ {
				share := readMs / float64(hops)
				pt := a.panelPoint(0.56, 0.86, y, y+0.07)
				a.moveTo(final, pt, share*0.55, false)
				a.hold(final, share*0.45)
				y = min(y+0.09+a.rnd.Float64()*0.13, 0.78)
			}
		}
	}
	outro := baseCtx(set.final[len(steps)-1], len(steps)-1)
	outro.historyBack = true
	a.hold(outro, 750)

	stats.Frames = a.frames
	stats.Duration = a.elapsed
	stats.Width, stats.Height = layout.outW, layout.outH
	return stats, a.err
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	return string(d)
}
