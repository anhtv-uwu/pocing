package render

import (
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/anhtv-uwu/pocing/highlight"
)

const (
	httpDividerW    = 2
	httpDefaultCols = 90
)

// HTTPConfig holds parameters for HTTP request/response evidence rendering.
type HTTPConfig struct {
	Request    string
	Response   string
	RequestHL  highlight.Marks
	ResponseHL highlight.Marks
	// Literals to find and mark in whichever panel contains them.
	Mark []string

	// Line specs (with gap sentinels) limiting each panel; nil renders all.
	RequestLines  []int
	ResponseLines []int
	// Context lines to keep either side of each mark. Resolved here rather than
	// by the caller because --mark's matches are only known after tokenizing.
	Context int

	WrapWidth int // columns per panel (0 = httpDefaultCols)

	// Dark selects Burp's dark theme; the default is Burp's light theme.
	// There is deliberately no free theme field. HTTP evidence always renders
	// in a Burp palette: a report reader recognises a proxy capture at a
	// glance, and a Dracula-coloured pane labelled Request/Response/Pretty/
	// Raw/Hex is a screenshot of an application that does not exist.
	Dark bool
	// Bold draws the light theme's message text in DejaVu Sans Mono Bold;
	// Burp itself uses the regular weight.
	Bold bool
	// RawHTML keeps markup bodies as sent instead of Burp's re-indented
	// Pretty view.
	RawHTML bool
	// MaxRows caps each panel's visible rows; longer panels show a Burp-style
	// scrollbar. 0 = DefaultHTTPMaxRows, negative = no cap.
	MaxRows int
	// Caret lines for the current-line band in the request and response
	// (0 = line 1, negative = none).
	RequestCaret, ResponseCaret int
	// MinHeight pads both panels to at least this height. A video of several
	// Repeater tabs needs every frame the same size, the way a real Burp
	// window does not resize when a shorter message is shown.
	MinHeight int
	// RequestScroll and ResponseScroll are the logical lines each capped
	// panel starts at, like an editor scrolled mid-message (0 = top, or
	// centred on the highlights).
	RequestScroll, ResponseScroll int
}

// themeFor is the Burp palette an HTTP render uses.
func (cfg *HTTPConfig) themeFor() *Theme {
	if cfg.Dark {
		return BurpTheme
	}
	return BurpLightTheme
}

func tokenizeHTTP(src, filename string, theme *Theme, rawHTML bool) ([]highlight.LineTokens, error) {
	if theme.HTTPSyntax != nil {
		return highlight.TokenizeBurpHTTPWith(src, *theme.HTTPSyntax, highlight.BurpOptions{RawHTML: rawHTML, KeepFinalLine: theme.BurpLayout}), nil
	}
	return highlight.Tokenize(src, "http", filename, theme.Chroma)
}

// RenderHTTP renders a side-by-side HTTP request/response evidence image.
func RenderHTTP(cfg *HTTPConfig) (*image.NRGBA, error) {
	theme := cfg.themeFor()

	wrapCols := cfg.WrapWidth
	if wrapCols <= 0 {
		wrapCols = httpDefaultCols
		if theme.BurpLayout {
			wrapCols = lightWrapCols
		}
	}
	maxRows := cfg.MaxRows
	switch {
	case maxRows == 0:
		maxRows = DefaultHTTPMaxRows
	case maxRows < 0:
		maxRows = 0
	}

	reqLines, err := tokenizeHTTP(cfg.Request, "request.http", theme, cfg.RawHTML)
	if err != nil {
		return nil, fmt.Errorf("tokenize request: %w", err)
	}
	resLines, err := tokenizeHTTP(cfg.Response, "response.http", theme, cfg.RawHTML)
	if err != nil {
		return nil, fmt.Errorf("tokenize response: %w", err)
	}

	// Literals are located in the full capture, before any trimming: --context
	// has to be able to center the view on a match.
	reqHL, resHL := cfg.RequestHL, cfg.ResponseHL
	for _, needle := range cfg.Mark {
		inReq := highlight.FindLiteral(reqLines, needle)
		inRes := highlight.FindLiteral(resLines, needle)
		if inReq == nil && inRes == nil {
			fmt.Fprintf(os.Stderr, "pocing: warning: --mark %q is not in the capture\n", needle)
			continue
		}
		reqHL = reqHL.Merge(inReq)
		resHL = resHL.Merge(inRes)
	}

	// A 3000-line body is taller than any viewer can open, so trim to what
	// matters. Gap bands report what was left out.
	reqSpec, resSpec := cfg.RequestLines, cfg.ResponseLines
	if s := highlight.ContextSpec(reqHL, cfg.Context); s != nil {
		reqSpec = s
	}
	if s := highlight.ContextSpec(resHL, cfg.Context); s != nil {
		resSpec = s
	}
	reqLines = highlight.FilterLines(reqLines, reqSpec)
	resLines = highlight.FilterLines(resLines, resSpec)
	if len(reqLines) == 0 {
		return nil, fmt.Errorf("--nr matched no request line")
	}
	if len(resLines) == 0 {
		return nil, fmt.Errorf("--ns matched no response line")
	}

	// Tabs read the whole capture, not the trimmed view: in Burp an editor tab
	// reflects the message it holds, not how far you scrolled.
	req := &Config{
		Lines: reqLines, Title: "Request", HighlightLines: reqHL,
		Theme: theme, Wrap: true, WrapWidth: wrapCols, HTTPMode: true,
		Bold: cfg.Bold, MaxRows: maxRows, CaretLine: cfg.RequestCaret,
		MinHeight: cfg.MinHeight, ScrollLine: cfg.RequestScroll,
		httpTabs: burpTabs("Request", cfg.Request),
	}
	res := &Config{
		Lines: resLines, Title: "Response", HighlightLines: resHL,
		Theme: theme, Wrap: true, WrapWidth: wrapCols, HTTPMode: true,
		Bold: cfg.Bold, MaxRows: maxRows, CaretLine: cfg.ResponseCaret,
		MinHeight: cfg.MinHeight, ScrollLine: cfg.ResponseScroll,
		httpTabs: burpTabs("Response", cfg.Response),
	}

	reqImg, resImg, err := renderPair(req, res)
	if err != nil {
		return nil, err
	}
	// No window chrome here: a Burp screenshot is a flush pane, and evidence
	// that looks like it came straight out of Burp reads as more credible.
	var pane *image.NRGBA
	if theme.BurpLayout {
		pane = composeLightHTTP(reqImg, resImg, theme.UI)
	} else {
		pane = composeHTTP(reqImg, resImg, theme.UI)
	}
	return pane, nil
}

// HTTPVisualRows counts the wrapped rows each panel would show before any
// viewport cap — how far a reader (or a scrolling video) can travel. Line
// specs in cfg narrow the document first, exactly as RenderHTTP does.
func HTTPVisualRows(cfg *HTTPConfig) (reqRows, resRows int, err error) {
	theme := cfg.themeFor()
	wrapCols := cfg.WrapWidth
	if wrapCols <= 0 {
		wrapCols = httpDefaultCols
		if theme.BurpLayout {
			wrapCols = lightWrapCols
		}
	}
	rows := func(src, name string, spec []int) (int, error) {
		lines, err := tokenizeHTTP(src, name, theme, cfg.RawHTML)
		if err != nil {
			return 0, err
		}
		lines = highlight.FilterLines(lines, spec)
		return len(buildVisualLinesMode(lines, wrapCols, theme.BurpLayout)), nil
	}
	if reqRows, err = rows(cfg.Request, "request.http", cfg.RequestLines); err != nil {
		return 0, 0, err
	}
	if resRows, err = rows(cfg.Response, "response.http", cfg.ResponseLines); err != nil {
		return 0, 0, err
	}
	return reqRows, resRows, nil
}

// renderPair renders both panels at the same height, so the shorter one's
// gutter and separator run the full length instead of stopping mid-image.
func renderPair(a, b *Config) (*image.NRGBA, *image.NRGBA, error) {
	imgA, err := Render(a)
	if err != nil {
		return nil, nil, fmt.Errorf("render %s: %w", a.Title, err)
	}
	imgB, err := Render(b)
	if err != nil {
		return nil, nil, fmt.Errorf("render %s: %w", b.Title, err)
	}

	h := max(imgA.Bounds().Dy(), imgB.Bounds().Dy())
	if imgA.Bounds().Dy() < h {
		a.MinHeight, a.noWarn = h, true
		if imgA, err = Render(a); err != nil {
			return nil, nil, fmt.Errorf("render %s: %w", a.Title, err)
		}
	}
	if imgB.Bounds().Dy() < h {
		b.MinHeight, b.noWarn = h, true
		if imgB, err = Render(b); err != nil {
			return nil, nil, fmt.Errorf("render %s: %w", b.Title, err)
		}
	}
	return imgA, imgB, nil
}

// composeHTTP places two equal-height panels side by side with a divider.
func composeHTTP(left, right *image.NRGBA, ui UIColors) *image.NRGBA {
	lw, rw := left.Bounds().Dx(), right.Bounds().Dx()
	h := max(left.Bounds().Dy(), right.Bounds().Dy())

	out := image.NewNRGBA(image.Rect(0, 0, lw+httpDividerW+rw, h))
	fillRect(out, out.Bounds(), ui.Bg)

	draw.Draw(out, image.Rect(0, 0, lw, h), left, left.Bounds().Min, draw.Src)
	fillRect(out, image.Rect(lw, 0, lw+httpDividerW, h), ui.GutterSep)
	draw.Draw(out, image.Rect(lw+httpDividerW, 0, lw+httpDividerW+rw, h), right, right.Bounds().Min, draw.Src)

	// Hairline around the pane, like Burp's split container.
	drawRectOutline(out, out.Bounds(), ui.TabBorder, 1)

	return out
}

// Burp light's split is a single 1px (2x: 2px) rule in the border grey.
const lightDividerW = 2

// composeLightHTTP places two equal-height light panels side by side.
func composeLightHTTP(left, right *image.NRGBA, ui UIColors) *image.NRGBA {
	lw, rw := left.Bounds().Dx(), right.Bounds().Dx()
	h := max(left.Bounds().Dy(), right.Bounds().Dy())

	out := image.NewNRGBA(image.Rect(0, 0, lw+lightDividerW+rw, h))
	fillRect(out, out.Bounds(), ui.Bg)
	draw.Draw(out, image.Rect(0, 0, lw, h), left, left.Bounds().Min, draw.Src)
	fillRect(out, image.Rect(lw, 0, lw+lightDividerW, h), ui.TabBorder)
	draw.Draw(out, image.Rect(lw+lightDividerW, 0, lw+lightDividerW+rw, h), right, right.Bounds().Min, draw.Src)
	return out
}

const burpTabGap = 15

type burpTab struct {
	label    string
	disabled bool // Burp dims a view that cannot render the current body
}

// jwtRe matches a compact JWS: two base64url segments that both decode to a
// JSON object, so both start with the "eyJ" that encodes `{"`.
var jwtRe = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}`)

// htmlRe recognises markup Burp's Render view can display. The opening tag
// needs a delimiter after it, or prose like "not <html-ish" counts as markup.
var htmlRe = regexp.MustCompile(`(?i)content-type:[ \t]*text/html|<!doctype[ \t]+html|<html[ \t\r\n>]`)

// isHTML reports whether a response body is markup Burp could render.
func isHTML(message string) bool { return htmlRe.MatchString(message) }

// imageRe recognises image responses, which Burp's Render view also draws.
var imageRe = regexp.MustCompile(`(?i)content-type:[ \t]*image/`)

// canRender reports whether Burp's Render tab has anything to show: HTML or
// image content, per its own documentation.
func canRender(message string) bool { return isHTML(message) || imageRe.MatchString(message) }

// graphqlQueryRe pulls the quoted "query" value out of a JSON-ish blob, for
// bodies (multipart operations) that are not JSON as a whole.
var graphqlQueryRe = regexp.MustCompile(`"query"\s*:\s*("(?:[^"\\]|\\.)*")`)

// looksGraphQL reports whether text opens like a GraphQL document: a bare
// selection set or an operation/fragment keyword.
func looksGraphQL(s string) bool {
	s = strings.TrimSpace(s)
	for strings.HasPrefix(s, "#") { // leading comment lines
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return false
		}
		s = strings.TrimSpace(s[i+1:])
	}
	if strings.HasPrefix(s, "{") {
		return true
	}
	for _, kw := range []string{"query", "mutation", "subscription", "fragment"} {
		if s == kw || strings.HasPrefix(s, kw+" ") || strings.HasPrefix(s, kw+"{") ||
			strings.HasPrefix(s, kw+"(") || strings.HasPrefix(s, kw+"\n") || strings.HasPrefix(s, kw+"\t") {
			return true
		}
	}
	return false
}

// jsonHasGraphQLQuery reports whether a JSON value — one request object or
// a batch of them — carries a GraphQL "query" string, possibly nested in
// the graphql-multipart "operations" field.
func jsonHasGraphQLQuery(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		if q, ok := t["query"].(string); ok && looksGraphQL(q) {
			return true
		}
		if ops, ok := t["operations"]; ok {
			return jsonHasGraphQLQuery(ops)
		}
	case []any:
		for _, e := range t {
			if jsonHasGraphQLQuery(e) {
				return true
			}
		}
	case string:
		var inner any
		return json.Unmarshal([]byte(t), &inner) == nil && jsonHasGraphQLQuery(inner)
	}
	return false
}

// isGraphQL reports whether Burp would detect a GraphQL request here and
// add its GraphQL editor tab: an application/graphql body, a JSON (or
// batched / multipart-operations) body carrying a query, or a query
// parameter in the URL or form body holding one.
func isGraphQL(message string) bool {
	head, body, _ := strings.Cut(message, "\r\n\r\n")
	if body == "" {
		head, body, _ = strings.Cut(message, "\n\n")
	}
	lowerHead := strings.ToLower(head)
	ctype := ""
	for _, ln := range strings.FieldsFunc(lowerHead, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if v, ok := strings.CutPrefix(ln, "content-type:"); ok {
			ctype = strings.TrimSpace(v)
		}
	}
	if strings.Contains(ctype, "application/graphql") {
		return looksGraphQL(body)
	}
	if trimmed := strings.TrimSpace(body); strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var v any
		if json.Unmarshal([]byte(trimmed), &v) == nil && jsonHasGraphQLQuery(v) {
			return true
		}
	}
	if strings.Contains(ctype, "multipart/") {
		// The operations field carries the JSON among the mime parts.
		if m := graphqlQueryRe.FindStringSubmatch(body); m != nil {
			var q string
			if json.Unmarshal([]byte(m[1]), &q) == nil && looksGraphQL(q) {
				return true
			}
		}
	}
	// GET-style: ?query=... in the request target, or a form field.
	target := ""
	if first, _, _ := strings.Cut(head, "\n"); len(strings.Fields(first)) >= 2 {
		target = strings.Fields(first)[1]
	}
	_, rawQuery, _ := strings.Cut(target, "?")
	for _, raw := range []string{rawQuery, body} {
		if vals, err := url.ParseQuery(raw); err == nil {
			if q := vals.Get("query"); q != "" && looksGraphQL(q) {
				return true
			}
			if ops := vals.Get("operations"); ops != "" && jsonHasGraphQLQueryString(ops) {
				return true
			}
		}
	}
	return false
}

func jsonHasGraphQLQueryString(s string) bool {
	var v any
	return json.Unmarshal([]byte(s), &v) == nil && jsonHasGraphQLQuery(v)
}

// burpTabs is the view strip Burp shows above a message editor. Beyond the
// Pretty/Raw/Hex defaults (plus Render on responses), Burp adds an editor
// tab per detected payload type: a GraphQL tab when it detects a GraphQL
// request, and — with the JWT Editor extension installed, as on most
// testers' Burps — a JSON Web Token tab when the request bears a JWT.
func burpTabs(panel, message string) []burpTab {
	tabs := []burpTab{{label: "Pretty"}, {label: "Raw"}, {label: "Hex"}}
	if panel == "Response" {
		// Render only works on markup and images, so Burp greys it out
		// for anything else.
		return append(tabs, burpTab{label: "Render", disabled: !canRender(message)})
	}
	if isGraphQL(message) {
		tabs = append(tabs, burpTab{label: "GraphQL"})
	}
	if jwtRe.MatchString(message) {
		tabs = append(tabs, burpTab{label: "JSON Web Token"})
	}
	return tabs
}

// drawHTTPPanelHeader draws Burp Suite's message-editor header: a title strip
// over a row of view tabs, with the active tab underlined in the accent color.
func drawHTTPPanelHeader(img *image.NRGBA, l *layout, cfg *Config, ui UIColors) {
	// Title strip, closed by a hairline so it reads as its own band. The title
	// takes the larger code face: in Burp it outranks the tab labels.
	fillRect(img, image.Rect(0, 0, l.totalWidth, burpTitleH), ui.TabBarBg)
	fillRect(img, image.Rect(0, burpTitleH-1, l.totalWidth, burpTitleH), ui.TabBorder)
	drawString(img, l.face, cfg.Title, burpTitleX, l.baselineIn(0, burpTitleH-1), ui.TabText)

	// Tab row
	tabTop := burpTitleH
	tabBottom := tabTop + burpTabRowH
	fillRect(img, image.Rect(0, tabTop, l.totalWidth, tabBottom), ui.ActiveTab)
	fillRect(img, image.Rect(0, tabBottom-1, l.totalWidth, tabBottom), ui.TabBorder)

	// Sit the labels above the baseline of the row so the active tab's
	// underline is clearly a tab indicator and not a text decoration.
	baseline := l.baselineUI(tabTop, burpTabRowH-burpTabUnderlineH-7)
	x := burpTitleX
	for i, tab := range cfg.httpTabs {
		w := textWidth(l.uiFace, tab.label)
		fg := ui.LineNumFg
		if tab.disabled {
			fg = ui.GapFg
		}
		if i == 0 { // Pretty is the active view
			fg = ui.TabText
			fillRect(img, image.Rect(x, tabBottom-burpTabUnderlineH, x+w+2*burpTabGap, tabBottom),
				ui.TabAccent)
		}
		drawString(img, l.uiFace, tab.label, x+burpTabGap, baseline, fg)
		x += w + 2*burpTabGap
	}

	// Burp's right-hand controls, right-aligned: hide-headers, pretty-print
	// (lit when active), show-non-printing, and the editor menu.
	ix := l.totalWidth - burpTitleX - burpControlsWidth(l.metrics)
	iconBaseline := tabTop + (burpTabRowH+l.iconAscent)/2 - 1
	textBaseline := l.baselineUI(tabTop, burpTabRowH)
	for _, c := range burpControls {
		if c.text != "" {
			drawString(img, l.uiFace, c.text, ix, textBaseline, ui.LineNumFg)
			ix += textWidth(l.uiFace, c.text) + burpTabGap
			continue
		}
		fg := ui.LineNumFg
		if c.active {
			// Bright, not accent-colored: in evidence the only loud thing
			// should be the highlight box marking the finding.
			fg = ui.TabText
		}
		drawString(img, l.iconFace, string(c.glyph), ix, iconBaseline, fg)
		ix += l.iconW + burpTabGap
	}
}

// burpControl is one item in the editor's right-hand control strip. Burp mixes
// glyphs with a literal "\n" label, so an item is either a glyph or text.
type burpControl struct {
	glyph  rune
	text   string
	active bool
}

var burpControls = []burpControl{
	{glyph: '\ue668'},               // hide headers (eye with slash)
	{glyph: '\uf039', active: true}, // pretty-print, shown as the active toggle
	{text: `\n`},                    // show non-printing characters
	{glyph: '\uf0c9'},               // editor menu
}

func burpControlsWidth(m *metrics) int {
	w := 0
	for _, c := range burpControls {
		if c.text != "" {
			w += textWidth(m.uiFace, c.text) + burpTabGap
			continue
		}
		w += m.iconW + burpTabGap
	}
	return w
}
