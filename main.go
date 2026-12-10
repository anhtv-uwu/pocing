package main

import (
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alecthomas/kong"
	"github.com/anhtv-uwu/pocing/highlight"
	"github.com/anhtv-uwu/pocing/render"
	"github.com/anhtv-uwu/pocing/video"
	"golang.org/x/text/unicode/norm"
)

// decode turns a capture on disk into text the renderer can lay out.
//
// Three things are fixed here rather than anywhere downstream, because every
// later stage counts runes and would faithfully lay out the damage:
//
//   - A UTF-8 BOM, which editors on Windows add, would otherwise become the
//     first character of line 1 and stop the request line being recognised.
//   - Invalid bytes (a capture saved as Windows-1258 or Latin-1, or a binary
//     body) become one U+FFFD each instead of splitting a rune mid-sequence.
//   - Decomposed text is composed: in a monospace font a combining mark is a
//     full-width spacing glyph, so "tiế\u0301ng" saved in NFD — which is what
//     macOS filesystems and some HTTP clients hand over — would print its
//     tone marks in their own columns, beside the letters instead of above
//     them. NFC puts each syllable back into one precomposed rune, one cell.
//
// --mark needles go through the same door (decodeArgs): a needle has to be
// normalised exactly as the capture was, or a Vietnamese string copied from a
// macOS source — decomposed by default — would match nothing in text that is
// plainly visible in the image, which is the silently unmarked screenshot the
// --mark warning exists to prevent.
func decode(b []byte) string {
	s := strings.TrimPrefix(string(b), "\ufeff")
	return norm.NFC.String(validUTF8(s))
}

// validUTF8 replaces each invalid byte with U+FFFD — one per byte, not one per
// run, which is what strings.ToValidUTF8 would do. A response body that is
// really a PNG or a gzip stream has to keep its length: collapsing a run of
// eight bad bytes into a single box both understates how much binary came back
// and shifts every column after it, so a --hs column spec written against the
// capture would point somewhere else.
func validUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n <= 1 {
			b.WriteRune(utf8.RuneError)
			i++
			continue
		}
		b.WriteString(s[i : i+n])
		i += n
	}
	return b.String()
}

// decodeArgs applies decode to every value of a repeatable text flag.
func decodeArgs(vs []string) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = decode([]byte(v))
	}
	return out
}

// SnapCmd renders a single code file.
type SnapCmd struct {
	File       string   `arg:"" optional:"" help:"Source file to render (reads stdin if omitted)."`
	Lang       string   `short:"l" help:"Language for syntax highlighting (auto-detected if omitted)."`
	Lines      string   `short:"n" help:"Lines to include, e.g. '1,5,10-20'. Ignored when --context is set."`
	Highlight  string   `short:"H" help:"Regions to highlight: '15', '13,15', '10-20', or '15:20-45' for columns."`
	Mark       []string `short:"m" help:"Highlight every occurrence of this text. Repeatable."`
	Label      string   `short:"L" help:"Caption strip stating what the image proves."`
	Context    int      `short:"c" default:"0" help:"Include N context lines around each highlighted line (requires --highlight)."`
	Wrap       bool     `short:"w" help:"Wrap long lines at a column boundary."`
	WrapWidth  int      `name:"wrap-width" default:"0" help:"Columns per row (default: 100, minimum 20). Implies --wrap."`
	Output     string   `short:"o" default:"output.png" help:"Output PNG file path."`
	Title      string   `short:"t" help:"Title shown in the tab bar (defaults to file basename)."`
	Theme      string   `short:"T" default:"vscode-dark" help:"Color theme. Use --list-themes to see options."`
	ListThemes bool     `name:"list-themes" help:"Print available themes and exit."`
}

// HTTPCmd renders a side-by-side HTTP request/response evidence image.
type HTTPCmd struct {
	Request   string   `short:"r" required:"" help:"File containing the HTTP request."`
	Response  string   `short:"s" required:"" help:"File containing the HTTP response."`
	ReqHL     string   `name:"hr" help:"Regions to highlight in request: '8-9' or '8:20-45' for columns."`
	ResHL     string   `name:"hs" help:"Regions to highlight in response: '4' or '4:12-60' for columns."`
	Mark      []string `short:"m" help:"Highlight every occurrence of this text in either panel. Repeatable."`
	ReqLines  string   `name:"nr" help:"Lines to include from the request, e.g. '1-20'."`
	ResLines  string   `name:"ns" help:"Lines to include from the response, e.g. '1-30'."`
	Context   int      `short:"c" default:"0" help:"Include N context lines around each highlighted line; applies per panel."`
	WrapWidth int      `name:"wrap-width" default:"0" help:"Columns per panel (default: 71; minimum 20)."`
	Theme     string   `name:"theme" default:"light" enum:"light,dark,burp-light,burp-dark,burp" help:"Burp palette: light (default) or dark."`
	Bold      bool     `name:"bold" help:"Draw message text in DejaVu Sans Mono Bold (Burp itself uses regular)."`
	Regular   bool     `name:"regular" hidden:"" help:"Deprecated no-op: regular weight is now the default."`
	RawHTML   bool     `name:"raw-html" help:"Show HTML bodies as sent instead of Burp's re-indented Pretty view."`
	MaxLines  int      `name:"max-lines" default:"32" help:"Visible rows per panel; longer panels get a Burp-style scrollbar (0 = show everything)."`
	CaretReq  int      `name:"caret-r" default:"1" help:"Request line carrying Burp's grey current-line band (0 = none)."`
	CaretRes  int      `name:"caret-s" default:"1" help:"Response line carrying Burp's grey current-line band (0 = none)."`
	ScrollReq int      `name:"scroll-r" default:"0" help:"Request line the view starts at, like a scrolled editor (0 = top or the highlights)."`
	ScrollRes int      `name:"scroll-s" default:"0" help:"Response line the view starts at, like a scrolled editor (0 = top or the highlights)."`
	Output    string   `short:"o" default:"output.png" help:"Output PNG file path."`
}

// VideoCmd records a chain of captures as a Burp Repeater screen recording:
// the cursor clicks each tab in turn, clicks Send, waits out a drawn network
// delay, and the response streams in. Burp's light theme only, for now.
type VideoCmd struct {
	Manifest    string   `name:"manifest" help:"JSON sequence file: {\"steps\":[{\"request\":\"…\",\"response\":\"…\"}]}."`
	Dir         string   `name:"dir" help:"Folder of 01-request.http/01-response.http pairs, played in order."`
	Pair        []string `name:"pair" sep:"none" help:"One request,response pair. Repeatable, in tab order."`
	Bundle      string   `name:"bundle" help:"A .poc.zip bundle from pocing curl."`
	NR          string   `name:"nr" help:"Request lines to show on every step, e.g. 1-20,30 (default: each step's own nr, else all)."`
	NS          string   `name:"ns" help:"Response lines to show on every step, e.g. 1-20,30 (default: each step's own ns, else all)."`
	NoScroll    bool     `name:"no-scroll" help:"Never scroll long messages; the view stays at each step's scroll_r/scroll_s."`
	Output      string   `short:"o" default:"poc.gif" help:"Output file (.gif or .mp4), or a folder with --format frames."`
	Format      string   `name:"format" help:"gif, mp4 or frames (default: from the output extension, else gif)."`
	FPS         int      `name:"fps" default:"30" help:"Frames per second."`
	Seed        int64    `name:"seed" default:"0" help:"Random seed for cursor and timing (0 = draw one and print it)."`
	MinDelay    int      `name:"min-delay" default:"450" help:"Fastest network wait, in milliseconds."`
	MaxDelay    int      `name:"max-delay" default:"2000" help:"Slowest network wait, in milliseconds."`
	Speed       float64  `name:"speed" default:"1" help:"Playback speed: 2 plays everything twice as fast."`
	Scale       float64  `name:"scale" default:"0.75" help:"Output size against the 2x render (0.5 = Burp at 1x, 1 = full retina, sharpest)."`
	WrapWidth   int      `name:"wrap-width" default:"0" help:"Columns per panel (default: 71; minimum 20)."`
	MaxLines    int      `name:"max-lines" default:"32" help:"Visible rows per panel (0 = show everything)."`
	Bold        bool     `name:"bold" help:"Draw message text in DejaVu Sans Mono Bold."`
	RawHTML     bool     `name:"raw-html" help:"Show HTML bodies as sent instead of Burp's Pretty view."`
	ClickRipple bool     `name:"click-ripple" help:"Stamp an expanding ring on each click."`
	FFmpeg      string   `name:"ffmpeg" help:"ffmpeg binary for MP4 output (default: ffmpeg on PATH)."`
}

// CurlCmd performs a curl command and appends the raw exchange to a pocing
// bundle, ready for `pocing video --bundle`.
type CurlCmd struct {
	Output   string   `short:"o" default:"chain.poc.zip" help:"Bundle to write or append to."`
	FromFile string   `name:"from-file" help:"Read the curl command from this file (a pasted 'Copy as cURL')."`
	Name     string   `name:"name" help:"Tab label for the captured step (default: numbered)."`
	New      bool     `name:"new" help:"Start a fresh bundle instead of appending."`
	Args     []string `arg:"" passthrough:"" optional:"" help:"The curl arguments, after --."`
}

var cli struct {
	Snap    SnapCmd  `cmd:"" default:"withargs" help:"Render a code file as a PNG screenshot."`
	HTTP    HTTPCmd  `cmd:"http" help:"Render HTTP request/response evidence (side-by-side)."`
	Video   VideoCmd `cmd:"video" help:"Record a request/response chain as a Burp Repeater video (light theme)."`
	Curl    CurlCmd  `cmd:"curl" help:"Run a curl command and capture the exchange into a bundle for pocing video."`
	Version bool     `short:"v" name:"version" help:"Print version and exit."`
}

// version is set by GoReleaser via -ldflags "-X main.version=..."
var version = "dev"

func main() {
	// Show help when called with no arguments and stdin is a terminal.
	if len(os.Args) == 1 {
		fi, err := os.Stdin.Stat()
		if err != nil || (fi.Mode()&os.ModeCharDevice) != 0 {
			fmt.Fprintln(os.Stderr, "pocing: no input. Run 'pocing --help' for usage.")
			os.Exit(1)
		}
	}

	ctx := kong.Parse(&cli,
		kong.Name("pocing"),
		kong.Description("Generate professional code & HTTP evidence screenshots for security audits."),
		kong.UsageOnError(),
	)

	if cli.Version {
		fmt.Println(version)
		os.Exit(0)
	}

	// ctx.Command() includes positional placeholders ("curl <args>"), so
	// dispatch on its first word.
	command := ""
	if f := strings.Fields(ctx.Command()); len(f) > 0 {
		command = f[0]
	}
	switch command {
	case "http":
		runHTTP(&cli.HTTP)
	case "video":
		runVideo(&cli.Video)
	case "curl":
		runCurl(&cli.Curl)
	default:
		runSnap(&cli.Snap)
	}
}

func runSnap(cmd *SnapCmd) {
	if cmd.ListThemes {
		names := make([]string, 0, len(render.Themes))
		for k := range render.Themes {
			names = append(names, k)
		}
		sort.Strings(names)
		fmt.Println("Available themes:")
		for _, name := range names {
			note := ""
			switch {
			case name == "vscode-dark":
				note = "  (default)"
			case render.Themes[name].HTTPOnly:
				note = "  (`pocing http` only \u2014 not for code)"
			}
			fmt.Printf("    %-20s  %s%s\n", name, render.Themes[name].Name, note)
		}
		os.Exit(0)
	}

	theme := resolveTheme(cmd.Theme)

	// Asking for a column width and not getting wrapping is never what anyone
	// meant, and the flag used to be silently ignored without --wrap.
	cmd.WrapWidth = clampWrapWidth(cmd.WrapWidth, false)
	if cmd.WrapWidth > 0 {
		cmd.Wrap = true
	}

	var src []byte
	var err error
	if cmd.File != "" {
		src, err = os.ReadFile(cmd.File)
	} else {
		// Not /dev/stdin: that path does not exist on Windows.
		src, err = io.ReadAll(os.Stdin)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: read input: %v\n", err)
		os.Exit(1)
	}

	title := cmd.Title
	if title == "" && cmd.File != "" {
		// Keep the relative path — in evidence, auth/views.py beats views.py.
		// Absolute paths leak the analyst's filesystem, so trim those.
		if filepath.IsAbs(cmd.File) {
			title = filepath.Base(cmd.File)
		} else {
			title = filepath.ToSlash(filepath.Clean(cmd.File))
		}
	}
	if title == "" {
		title = "code"
	}

	all, err := highlight.Tokenize(decode(src), cmd.Lang, cmd.File, theme.Chroma)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: tokenize: %v\n", err)
		os.Exit(1)
	}

	hlLines, err := highlight.ParseHighlightSpec(cmd.Highlight)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: parse highlight: %v\n", err)
		os.Exit(1)
	}

	// Merge before the guard: -m supplies marks just as -H does, and --context
	// centers on either.
	hlLines = hlLines.Merge(findMarks(all, decodeArgs(cmd.Mark)))
	if cmd.Context > 0 && len(hlLines) == 0 {
		fmt.Fprintf(os.Stderr, "pocing: --context needs --highlight or --mark to center on\n")
		os.Exit(1)
	}

	lineSpec := resolveLineSpec("--lines", cmd.Lines, hlLines, cmd.Context)
	lines := highlight.FilterLines(all, lineSpec)
	// A spec that matches nothing would emit a blank PNG at exit 0 — exactly the
	// kind of thing that reaches a report unnoticed.
	if len(lines) == 0 {
		fmt.Fprintf(os.Stderr, "pocing: no lines matched (file has %d lines)\n", len(all))
		os.Exit(1)
	}

	img, err := render.Render(&render.Config{
		Lines:          lines,
		Title:          title,
		HighlightLines: hlLines,
		Theme:          theme,
		Wrap:           cmd.Wrap,
		WrapWidth:      cmd.WrapWidth,
		Caption:        cmd.Label,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: render: %v\n", err)
		os.Exit(1)
	}

	writePNG(img, cmd.Output)
}

func runHTTP(cmd *HTTPCmd) {
	dark := cmd.Theme == "dark" || cmd.Theme == "burp-dark" || cmd.Theme == "burp"
	httpTheme := render.BurpLightTheme
	if dark {
		httpTheme = render.BurpTheme
	}
	cmd.WrapWidth = clampWrapWidthFor(cmd.WrapWidth, true, httpTheme)
	maxRows := cmd.MaxLines
	switch {
	case maxRows == 0:
		maxRows = -1 // no cap
	case maxRows < 0:
		fmt.Fprintf(os.Stderr, "pocing: --max-lines must be 0 or positive\n")
		os.Exit(1)
	case maxRows < 5:
		maxRows = 5
	}
	caret := func(n int) int {
		if n <= 0 {
			return -1 // no band
		}
		return n
	}

	reqSrc, err := os.ReadFile(cmd.Request)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: read request: %v\n", err)
		os.Exit(1)
	}
	resSrc, err := os.ReadFile(cmd.Response)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: read response: %v\n", err)
		os.Exit(1)
	}
	// An empty capture is a mistake upstream, not evidence of anything. The
	// check is on the decoded text: a file holding nothing but a byte order
	// mark is empty, however many bytes it takes up.
	reqText, resText := decode(reqSrc), decode(resSrc)
	if strings.TrimSpace(reqText) == "" {
		fmt.Fprintf(os.Stderr, "pocing: %s is empty\n", cmd.Request)
		os.Exit(1)
	}
	if strings.TrimSpace(resText) == "" {
		fmt.Fprintf(os.Stderr, "pocing: %s is empty\n", cmd.Response)
		os.Exit(1)
	}

	reqHL, err := highlight.ParseHighlightSpec(cmd.ReqHL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: parse --hr: %v\n", err)
		os.Exit(1)
	}
	resHL, err := highlight.ParseHighlightSpec(cmd.ResHL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: parse --hs: %v\n", err)
		os.Exit(1)
	}

	// --mark's matches are found while rendering, so they count here too.
	if cmd.Context > 0 && len(reqHL) == 0 && len(resHL) == 0 && len(cmd.Mark) == 0 {
		fmt.Fprintf(os.Stderr, "pocing: --context needs --hr, --hs or --mark to center on\n")
		os.Exit(1)
	}
	if cmd.Context > 0 {
		if cmd.ReqLines != "" {
			fmt.Fprintf(os.Stderr, "pocing: --context overrides --nr; ignoring it\n")
		}
		if cmd.ResLines != "" {
			fmt.Fprintf(os.Stderr, "pocing: --context overrides --ns; ignoring it\n")
		}
	}

	img, err := render.RenderHTTP(&render.HTTPConfig{
		Request:        reqText,
		Response:       resText,
		RequestHL:      reqHL,
		ResponseHL:     resHL,
		Mark:           decodeArgs(cmd.Mark),
		RequestLines:   parseLineSpec("--nr", cmd.ReqLines),
		ResponseLines:  parseLineSpec("--ns", cmd.ResLines),
		Context:        cmd.Context,
		WrapWidth:      cmd.WrapWidth,
		Dark:           dark,
		Bold:           cmd.Bold,
		RawHTML:        cmd.RawHTML,
		MaxRows:        maxRows,
		RequestCaret:   caret(cmd.CaretReq),
		ResponseCaret:  caret(cmd.CaretRes),
		RequestScroll:  cmd.ScrollReq,
		ResponseScroll: cmd.ScrollRes,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: render: %v\n", err)
		os.Exit(1)
	}

	writePNG(img, cmd.Output)
}

func runVideo(cmd *VideoCmd) {
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "pocing: "+format+"\n", args...)
		os.Exit(1)
	}
	modes := 0
	for _, on := range []bool{cmd.Manifest != "", cmd.Dir != "", len(cmd.Pair) > 0, cmd.Bundle != ""} {
		if on {
			modes++
		}
	}
	if modes != 1 {
		fail("video needs exactly one of --manifest, --dir, --pair or --bundle")
	}

	var steps []video.Step
	if cmd.Bundle != "" {
		loaded, err := video.LoadBundle(cmd.Bundle)
		if err != nil {
			fail("video: %v", err)
		}
		steps = loaded
		for i := range steps {
			steps[i].Request = decode([]byte(steps[i].Request))
			steps[i].Response = decode([]byte(steps[i].Response))
		}
	} else {
		var specs []video.StepSpec
		var err error
		switch {
		case cmd.Manifest != "":
			specs, err = video.LoadManifest(cmd.Manifest)
		case cmd.Dir != "":
			specs, err = video.LoadDir(cmd.Dir)
		default:
			specs, err = video.ParsePairs(cmd.Pair)
		}
		if err != nil {
			fail("video: %v", err)
		}
		steps = make([]video.Step, len(specs))
		for i, sp := range specs {
			reqSrc, err := os.ReadFile(sp.RequestPath)
			if err != nil {
				fail("read request: %v", err)
			}
			resSrc, err := os.ReadFile(sp.ResponsePath)
			if err != nil {
				fail("read response: %v", err)
			}
			steps[i] = video.Step{
				Name: sp.Name, Request: decode(reqSrc), Response: decode(resSrc),
				DelayMs: sp.DelayMs,
				NR:      sp.NR, NS: sp.NS, ScrollR: sp.ScrollR, ScrollS: sp.ScrollS,
			}
		}
	}
	for i := range steps {
		if cmd.NR != "" && steps[i].NR == "" {
			steps[i].NR = cmd.NR
		}
		if cmd.NS != "" && steps[i].NS == "" {
			steps[i].NS = cmd.NS
		}
		if strings.TrimSpace(steps[i].Request) == "" || strings.TrimSpace(steps[i].Response) == "" {
			fail("step %d: request and response must both be non-empty", i+1)
		}
	}

	format := strings.ToLower(cmd.Format)
	if format == "" {
		switch strings.ToLower(filepath.Ext(cmd.Output)) {
		case ".mp4":
			format = "mp4"
		default:
			format = "gif"
		}
	}
	if format != "gif" && format != "mp4" && format != "frames" {
		fail("--format %q: want gif, mp4 or frames", cmd.Format)
	}
	if format == "mp4" {
		if _, err := video.FFmpegAvailable(cmd.FFmpeg); err != nil {
			fail("MP4 output needs ffmpeg: %v (install ffmpeg, or write a .gif instead)", err)
		}
	}
	if cmd.MinDelay < 0 || cmd.MaxDelay < 0 {
		fail("--min-delay and --max-delay must not be negative")
	}
	maxRows := cmd.MaxLines
	switch {
	case maxRows == 0:
		maxRows = -1
	case maxRows < 0:
		fail("--max-lines must be 0 or positive")
	case maxRows < 5:
		maxRows = 5
	}

	// GIF and MP4 are written beside their destination and renamed over it,
	// the same promise writePNG makes: a failed run never replaces a good
	// clip with a truncated one.
	var enc video.Encoder
	var tmpFile *os.File
	var tmpName string
	switch format {
	case "frames":
		enc = video.NewFramesEncoder(cmd.Output)
	case "mp4":
		tmp, err := os.CreateTemp(filepath.Dir(cmd.Output), ".pocing-*.mp4")
		if err != nil {
			fail("create output: %v", err)
		}
		tmpName = tmp.Name()
		tmp.Close()
		enc = video.NewMP4Encoder(tmpName, cmd.FFmpeg, cmd.FPS)
	default:
		tmp, err := os.CreateTemp(filepath.Dir(cmd.Output), ".pocing-*.gif")
		if err != nil {
			fail("create output: %v", err)
		}
		tmpFile, tmpName = tmp, tmp.Name()
		enc = video.NewGIFEncoder(tmp, cmd.FPS)
	}
	cleanup := func() {
		if tmpFile != nil {
			tmpFile.Close()
		}
		if tmpName != "" {
			os.Remove(tmpName)
		}
	}

	stats, err := video.Generate(enc, steps, video.Config{
		FPS: cmd.FPS, Seed: cmd.Seed,
		MinDelay: time.Duration(cmd.MinDelay) * time.Millisecond,
		MaxDelay: time.Duration(cmd.MaxDelay) * time.Millisecond,
		Speed:    cmd.Speed, Scale: cmd.Scale,
		WrapWidth: clampWrapWidthFor(cmd.WrapWidth, true, render.BurpLightTheme),
		MaxRows:   maxRows,
		Bold:      cmd.Bold, RawHTML: cmd.RawHTML, ClickRipple: cmd.ClickRipple, NoScroll: cmd.NoScroll,
		Progress: func(msg string) { fmt.Fprintf(os.Stderr, "pocing: video: %s\n", msg) },
	})
	if err == nil {
		err = enc.Close()
	}
	if err != nil {
		cleanup()
		fail("video: %v", err)
	}
	if tmpFile != nil {
		if err := tmpFile.Close(); err != nil {
			cleanup()
			fail("write output: %v", err)
		}
		tmpFile = nil
	}
	if tmpName != "" {
		if err := os.Rename(tmpName, cmd.Output); err != nil {
			cleanup()
			fail("save output: %v", err)
		}
	}
	fmt.Printf("pocing: wrote %s (%d frames, %s, %dx%d, seed %d)\n",
		cmd.Output, stats.Frames, stats.Duration.Round(time.Millisecond), stats.Width, stats.Height, stats.Seed)
}

func runCurl(cmd *CurlCmd) {
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "pocing: "+format+"\n", args...)
		os.Exit(1)
	}
	args := cmd.Args
	if cmd.FromFile != "" {
		if len(args) > 0 {
			fail("curl takes either --from-file or curl arguments after --, not both")
		}
		src, err := os.ReadFile(cmd.FromFile)
		if err != nil {
			fail("read curl command: %v", err)
		}
		toks, err := tokenizeShell(decode(src))
		if err != nil {
			fail("parse %s: %v", cmd.FromFile, err)
		}
		args = toks
	}
	opts, err := parseCurlArgs(args)
	if err != nil {
		fail("curl: %v", err)
	}
	caps, err := captureCurl(opts)
	if len(caps) > 0 {
		steps := make([]video.BundleStep, len(caps))
		for i, c := range caps {
			name := cmd.Name
			if name != "" && len(caps) > 1 {
				name = fmt.Sprintf("%s-%d", name, i+1)
			}
			steps[i] = video.BundleStep{
				StepSpec: video.StepSpec{Name: name, DelayMs: c.ms},
				Request:  c.request, Response: c.response,
			}
			fmt.Printf("pocing: %s -> %s (%dms)\n", c.url, c.status, c.ms)
		}
		var total int
		if cmd.New {
			err = video.WriteBundle(cmd.Output, steps)
			total = len(steps)
		} else {
			total, err = video.AppendBundle(cmd.Output, steps)
		}
		if err == nil {
			fmt.Printf("pocing: %s now holds %d step(s); play it with: pocing video --bundle %s -o poc.gif\n", cmd.Output, total, cmd.Output)
		}
	}
	if err != nil {
		fail("curl: %v", err)
	}
}

// resolveLineSpec picks which lines to render: --context expands around each
// highlighted line, otherwise the explicit spec (empty = every line). Shared by
// both commands so `pocing http` trims the same way `pocing` does.
//
// Context only applies to a panel that has highlights to center on. In HTTP mode
// one side often carries none — the request in a response-only finding — and
// that side must still render, not abort the run.
func resolveLineSpec(flag, spec string, hl highlight.Marks, context int) []int {
	if s := highlight.ContextSpec(hl, context); s != nil {
		if spec != "" {
			fmt.Fprintf(os.Stderr, "pocing: --context overrides %s; ignoring it\n", flag)
		}
		return s
	}
	return parseLineSpec(flag, spec)
}

// parseLineSpec exits with the flag named, so an error points at what to edit.
func parseLineSpec(flag, spec string) []int {
	parsed, err := highlight.ParseLineSpec(spec)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: parse %s: %v\n", flag, err)
		os.Exit(1)
	}
	return parsed
}

// findMarks locates every literal the analyst passed with --mark. Anything that
// matches nothing is reported: a silently unmarked screenshot is the failure
// mode this whole tool exists to avoid.
func findMarks(lines []highlight.LineTokens, needles []string) highlight.Marks {
	var out highlight.Marks
	for _, needle := range needles {
		found := highlight.FindLiteral(lines, needle)
		if found == nil {
			fmt.Fprintf(os.Stderr, "pocing: warning: --mark %q matched nothing\n", needle)
			continue
		}
		out = out.Merge(found)
	}
	return out
}

// clampWrapWidth reports a too-narrow width once, at the flag level. Render
// clamps silently too, but doing it here keeps a two-panel HTTP run from
// printing the same complaint for each panel.
func clampWrapWidth(w int, httpMode bool) int { return clampWrapWidthFor(w, httpMode, nil) }

func clampWrapWidthFor(w int, httpMode bool, theme *render.Theme) int {
	const minCols = 20
	if w <= 0 {
		return w
	}
	if w < minCols {
		fmt.Fprintf(os.Stderr, "pocing: --wrap-width %d is below the %d-column minimum; using %d\n",
			w, minCols, minCols)
		return minCols
	}
	if max := render.MaxWrapColsFor(httpMode, theme); w > max {
		fmt.Fprintf(os.Stderr, "pocing: --wrap-width %d is wider than the canvas; wrapping at %d columns\n", w, max)
		return max
	}
	return w
}

func resolveTheme(name string) *render.Theme {
	theme, ok := render.Themes[strings.ToLower(name)]
	if !ok {
		fmt.Fprintf(os.Stderr, "pocing: unknown theme %q. Run --list-themes to see options.\n", name)
		os.Exit(1)
	}
	// Its style only covers the HTTP lexer's token types, so source code comes
	// out flat — every keyword falling back to the plain text color.
	if theme.HTTPOnly {
		fmt.Fprintf(os.Stderr,
			"pocing: theme %q is only for `pocing http`; source code renders without highlighting.\n"+
				"       Use vscode-dark (default) or run --list-themes.\n", name)
		os.Exit(1)
	}
	return theme
}

// writePNG encodes to a temporary file and renames it into place.
//
// Writing straight to path would truncate whatever is already there before
// encoding, and os.Exit skips deferred closes — so a failure part-way left a
// corrupt PNG where a good piece of evidence used to be.
func writePNG(img image.Image, path string) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".pocing-*.png")
	if err != nil {
		fmt.Fprintf(os.Stderr, "pocing: create output: %v\n", err)
		os.Exit(1)
	}
	tmpName := tmp.Name()

	fail := func(format string, args ...any) {
		tmp.Close()
		os.Remove(tmpName)
		fmt.Fprintf(os.Stderr, "pocing: "+format+"\n", args...)
		os.Exit(1)
	}
	if err := png.Encode(tmp, img); err != nil {
		fail("encode png: %v", err)
	}
	if err := tmp.Close(); err != nil {
		fail("write output: %v", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		fmt.Fprintf(os.Stderr, "pocing: save output: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("pocing: wrote %s\n", path)
}
