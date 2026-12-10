package video

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/anhtv-uwu/pocing/highlight"
	"github.com/anhtv-uwu/pocing/render"
	xdraw "golang.org/x/image/draw"
)

// Step is one Repeater tab: the request it holds and the response Send
// brings back.
type Step struct {
	Name     string // tab label; numbered when empty
	Request  string
	Response string
	DelayMs  int    // network wait; 0 draws a random one
	NR, NS   string // line ranges to show, like pocing http --nr/--ns
	ScrollR  int    // request line the view starts at (0 = top)
	ScrollS  int    // response line the view starts at (0 = top)
}

// Config controls the recording. Zero fields take the defaults noted.
type Config struct {
	FPS         int           // default 30
	Seed        int64         // 0 in Stats means the caller chose one; Generate records what it used
	MinDelay    time.Duration // fastest network wait, default 450ms
	MaxDelay    time.Duration // slowest network wait, default 2s
	Speed       float64       // 1 is real time; 2 plays everything twice as fast
	Scale       float64       // output size vs the 2x render, default 0.75 (1 = full retina)
	WrapWidth   int
	MaxRows     int // default render.DefaultHTTPMaxRows; negative shows everything
	Bold        bool
	RawHTML     bool
	ClickRipple bool // stamp an expanding ring on each click (not what Burp shows)
	NoScroll    bool // never scroll long messages (the view stays where ScrollR/ScrollS put it)
	Progress    func(string)
}

// Stats describes the clip Generate produced.
type Stats struct {
	Frames   int
	Duration time.Duration
	Width    int
	Height   int
	Seed     int64
	Delays   []time.Duration // the network wait drawn for each step
}

// stepLines is a step's parsed line ranges. A video carries no highlight
// or mark annotations — a real Burp recording shows none — so those stay a
// stills-only feature of `pocing http`.
type stepLines struct {
	reqLines, resLines []int
}

// Generate plays the whole chain into enc: for each step the cursor clicks
// the Repeater tab, looks at the request, clicks Send, waits while the
// request is in flight, and reads the response when it lands.
func Generate(enc Encoder, steps []Step, cfg Config) (Stats, error) {
	if len(steps) == 0 {
		return Stats{}, fmt.Errorf("no steps")
	}
	if cfg.FPS <= 0 {
		cfg.FPS = 30
	}
	if cfg.FPS > 60 {
		return Stats{}, fmt.Errorf("--fps %d is above 60", cfg.FPS)
	}
	if cfg.Scale == 0 {
		cfg.Scale = 0.75
	}
	if cfg.Scale < 0.1 || cfg.Scale > 1 {
		return Stats{}, fmt.Errorf("--scale %v is outside 0.1 to 1", cfg.Scale)
	}
	if cfg.Speed == 0 {
		cfg.Speed = 1
	}
	if cfg.Speed < 0.1 || cfg.Speed > 16 {
		return Stats{}, fmt.Errorf("--speed %v is outside 0.1 to 16", cfg.Speed)
	}
	if cfg.MinDelay <= 0 {
		cfg.MinDelay = 450 * time.Millisecond
	}
	if cfg.MaxDelay <= 0 {
		cfg.MaxDelay = 2 * time.Second
	}
	if cfg.MaxDelay < cfg.MinDelay {
		return Stats{}, fmt.Errorf("--max-delay is below --min-delay")
	}
	if cfg.Seed == 0 {
		cfg.Seed = time.Now().UnixNano()
	}
	rnd := rand.New(rand.NewSource(cfg.Seed))

	tabs := make([]string, len(steps))
	specs := make([]stepLines, len(steps))
	for i, s := range steps {
		if strings.TrimSpace(s.Request) == "" || strings.TrimSpace(s.Response) == "" {
			return Stats{}, fmt.Errorf("step %d: request and response must both be non-empty", i+1)
		}
		tabs[i] = s.Name
		if tabs[i] == "" {
			tabs[i] = fmt.Sprint(i + 1)
		}
		var err error
		if specs[i].reqLines, err = highlight.ParseLineSpec(s.NR); err != nil {
			return Stats{}, fmt.Errorf("step %d: nr: %w", i+1, err)
		}
		if specs[i].resLines, err = highlight.ParseLineSpec(s.NS); err != nil {
			return Stats{}, fmt.Errorf("step %d: ns: %w", i+1, err)
		}
		if s.ScrollR < 0 || s.ScrollS < 0 {
			return Stats{}, fmt.Errorf("step %d: scroll_r/scroll_s must not be negative", i+1)
		}
	}

	scenes, layout, err := buildScenes(steps, specs, cfg)
	if err != nil {
		return Stats{}, err
	}
	a := newAnimator(enc, cfg, rnd, tabs, scenes, layout, specs)
	stats, err := a.play(steps, layout)
	stats.Seed = cfg.Seed
	return stats, err
}

// sceneSet is every still the animation needs, as panel images (no chrome).
// Scrolled views are rendered on demand and cached, because how far the
// hand scrolls is only decided while the performance runs.
type sceneSet struct {
	panels []*image.NRGBA
	pre    []int // per step: its request, response still empty
	final  []int // per step: the whole response, landing in one go

	renderScroll func(i int, full bool, reqStart, resStart int) (*image.NRGBA, error)
	scrollCache  map[scrollKey]int
	maxW, maxH   int
	maxRows      int   // rows per view; scrolling exists only above this
	reqRows      []int // wrapped rows per step, after any line range
	resRows      []int
}

type scrollKey struct {
	step               int
	full               bool
	reqStart, resStart int
}

// releaseStep drops every panel rendered for a step whose performance is
// over. A step is shown once, in order, and never revisited after the next
// tab lands, so holding its pre/final/scrolled stills only grows memory
// with chain length — at full retina output, gigabytes of it.
func (s *sceneSet) releaseStep(step int) {
	s.panels[s.pre[step]] = nil
	s.panels[s.final[step]] = nil
	for k, id := range s.scrollCache {
		if k.step == step {
			s.panels[id] = nil
			delete(s.scrollCache, k)
		}
	}
}

func (s *sceneSet) scrollScene(step int, full bool, reqStart, resStart int) (int, error) {
	// A video view always opens at a definite line: 1 means the top, never
	// the stills' highlight-centred default, or a response would land
	// already scrolled to its mark.
	reqStart = max(reqStart, 1)
	if full {
		resStart = max(resStart, 1)
	}
	k := scrollKey{step, full, reqStart, resStart}
	if id, ok := s.scrollCache[k]; ok {
		return id, nil
	}
	img, err := s.renderScroll(step, full, reqStart, resStart)
	if err != nil {
		return 0, err
	}
	s.panels = append(s.panels, padTo(img, s.maxW, s.maxH))
	id := len(s.panels) - 1
	s.scrollCache[k] = id
	return id, nil
}

type videoLayout struct {
	fullW, fullH int // panels at render (2x) size
	outW, outH   int // whole frame at output size, chrome included
	chromeH      int // chrome height at output size
	geom         render.RepeaterGeom
}

// buildScenes renders each step's stills at one shared size. Burp's window
// does not shrink for a short message, so every panel is padded to the
// tallest step before a single frame is composed.
func buildScenes(steps []Step, specs []stepLines, cfg Config) (*sceneSet, videoLayout, error) {
	maxRows := cfg.MaxRows
	if maxRows == 0 {
		maxRows = render.DefaultHTTPMaxRows
	}
	renderPanels := func(i int, respText string, minH int, full bool, reqScroll, resScroll int) (*image.NRGBA, error) {
		hc := &render.HTTPConfig{
			Request: steps[i].Request, Response: respText,
			WrapWidth: cfg.WrapWidth,
			Bold:      cfg.Bold, RawHTML: cfg.RawHTML, MaxRows: maxRows,
			RequestLines: specs[i].reqLines, ResponseLines: specs[i].resLines,
			RequestCaret: 1, ResponseCaret: -1, MinHeight: minH,
			RequestScroll: reqScroll, ResponseScroll: resScroll,
		}
		if full {
			hc.ResponseCaret = 1
		}
		img, err := render.RenderHTTP(hc)
		if err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
		return img, nil
	}

	progress(cfg, "rendering panels")
	firstFinals := make([]*image.NRGBA, len(steps))
	maxW, maxH := 0, 0
	for i := range steps {
		img, err := renderPanels(i, steps[i].Response, 0, true, max(steps[i].ScrollR, 1), max(steps[i].ScrollS, 1))
		if err != nil {
			return nil, videoLayout{}, err
		}
		firstFinals[i] = img
		maxW = max(maxW, img.Bounds().Dx())
		maxH = max(maxH, img.Bounds().Dy())
	}

	set := &sceneSet{
		pre: make([]int, len(steps)), final: make([]int, len(steps)),
		scrollCache: map[scrollKey]int{}, maxRows: maxRows,
		reqRows: make([]int, len(steps)), resRows: make([]int, len(steps)),
	}
	set.renderScroll = func(i int, full bool, reqStart, resStart int) (*image.NRGBA, error) {
		resp := ""
		if full {
			resp = steps[i].Response
		}
		return renderPanels(i, resp, maxH, full, reqStart, resStart)
	}
	add := func(img *image.NRGBA) int {
		set.panels = append(set.panels, padTo(img, maxW, maxH))
		return len(set.panels) - 1
	}
	set.maxW, set.maxH = maxW, maxH
	for i := range steps {
		reqStart, resStart := max(steps[i].ScrollR, 1), max(steps[i].ScrollS, 1)
		pre, err := renderPanels(i, "", maxH, false, reqStart, 0)
		if err != nil {
			return nil, videoLayout{}, err
		}
		set.pre[i] = add(pre)
		set.scrollCache[scrollKey{i, false, reqStart, 0}] = set.pre[i]
		final := firstFinals[i]
		if final.Bounds().Dy() < maxH {
			if final, err = renderPanels(i, steps[i].Response, maxH, true, reqStart, resStart); err != nil {
				return nil, videoLayout{}, err
			}
		}
		set.final[i] = add(final)
		set.scrollCache[scrollKey{i, true, reqStart, resStart}] = set.final[i]

		set.reqRows[i], set.resRows[i], err = render.HTTPVisualRows(&render.HTTPConfig{
			Request: steps[i].Request, Response: steps[i].Response,
			WrapWidth: cfg.WrapWidth, RawHTML: cfg.RawHTML,
			RequestLines: specs[i].reqLines, ResponseLines: specs[i].resLines,
		})
		if err != nil {
			return nil, videoLayout{}, fmt.Errorf("step %d: %w", i+1, err)
		}
	}

	tabs := make([]string, len(steps))
	for i, s := range steps {
		tabs[i] = s.Name
		if tabs[i] == "" {
			tabs[i] = fmt.Sprint(i + 1)
		}
	}
	geomFull, err := render.RepeaterGeometry(tabs, maxW)
	if err != nil {
		return nil, videoLayout{}, err
	}
	layout := videoLayout{fullW: maxW, fullH: maxH}
	layout.outW = int(math.Round(float64(maxW) * cfg.Scale))
	layout.outH = int(math.Round(float64(geomFull.Height+maxH) * cfg.Scale))
	layout.chromeH = int(math.Round(float64(geomFull.Height) * cfg.Scale))
	layout.geom = scaleGeom(geomFull, cfg.Scale)
	return set, layout, nil
}

func scaleGeom(g render.RepeaterGeom, s float64) render.RepeaterGeom {
	scale := func(r image.Rectangle) image.Rectangle {
		return image.Rect(
			int(math.Round(float64(r.Min.X)*s)), int(math.Round(float64(r.Min.Y)*s)),
			int(math.Round(float64(r.Max.X)*s)), int(math.Round(float64(r.Max.Y)*s)))
	}
	out := render.RepeaterGeom{Height: int(math.Round(float64(g.Height) * s)), Plus: scale(g.Plus), Send: scale(g.Send), Cancel: scale(g.Cancel)}
	for _, r := range g.Tabs {
		out.Tabs = append(out.Tabs, scale(r))
	}
	return out
}

func padTo(img *image.NRGBA, w, h int) *image.NRGBA {
	if img.Bounds().Dx() == w && img.Bounds().Dy() == h {
		return img
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Rect, image.NewUniform(render.BurpLightTheme.UI.Bg), image.Point{}, draw.Src)
	draw.Draw(out, img.Bounds(), img, img.Bounds().Min, draw.Src)
	return out
}

func progress(cfg Config, msg string) {
	if cfg.Progress != nil {
		cfg.Progress(msg)
	}
}

// scaleImage shrinks a composed variant to output size, once per variant.
func scaleImage(src *image.NRGBA, w, h int) *image.NRGBA {
	if src.Bounds().Dx() == w && src.Bounds().Dy() == h {
		return src
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(out, out.Rect, src, src.Bounds(), xdraw.Src, nil)
	return out
}
