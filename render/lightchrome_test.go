package render

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anhtv-uwu/pocing/highlight"
)

func longResponse(n int) string {
	var b strings.Builder
	b.WriteString("HTTP/1.1 200 OK\nContent-Type: text/plain\n\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "row %d\n", i)
	}
	return b.String()
}

// --max-lines caps the panel height and the view centres the marked rows.
func TestLightViewportCapsAndCentres(t *testing.T) {
	res := longResponse(200)
	capped, err := RenderHTTP(&HTTPConfig{Request: "GET / HTTP/1.1\n", Response: res})
	if err != nil {
		t.Fatal(err)
	}
	full, err := RenderHTTP(&HTTPConfig{Request: "GET / HTTP/1.1\n", Response: res, MaxRows: -1})
	if err != nil {
		t.Fatal(err)
	}
	if capped.Bounds().Dy() >= full.Bounds().Dy() {
		t.Fatalf("capped %d should be shorter than full %d", capped.Bounds().Dy(), full.Bounds().Dy())
	}

	lines := lightLines(t, res)
	vls := buildVisualLinesMode(lines, 71, true)
	cfg := &Config{HTTPMode: true, MaxRows: 10, HighlightLines: highlight.Marks{150: nil}}
	view, sc := viewport(vls, cfg)
	if sc == nil || sc.total != len(vls) || sc.visible != 10 {
		t.Fatalf("scroll state = %+v", sc)
	}
	if len(view) != 11 { // ten rows and the peek row
		t.Fatalf("view has %d rows, want 11", len(view))
	}
	found := false
	for i, vl := range view {
		if vl.lineNum == 150 {
			found = true
			if i < 3 || i > 7 {
				t.Errorf("marked row at view index %d, want it near the middle", i)
			}
		}
	}
	if !found {
		t.Error("marked line not in the view")
	}
}

// A capped panel draws a grey thumb in the scroll lane; an uncapped one only
// the track.
func TestLightScrollThumb(t *testing.T) {
	ui := BurpLightTheme.UI
	thumbIn := func(cfg *HTTPConfig) bool {
		img, err := RenderHTTP(cfg)
		if err != nil {
			t.Fatal(err)
		}
		x := img.Bounds().Dx() - lightThumbInset - lightThumbW/2 - 1
		for y := lightHeaderH; y < img.Bounds().Dy()-lightFooterH; y++ {
			if img.NRGBAAt(x, y) == ui.ScrollThumb {
				return true
			}
		}
		return false
	}
	if !thumbIn(&HTTPConfig{Request: "GET / HTTP/1.1\n", Response: longResponse(100)}) {
		t.Error("capped panel has no scroll thumb")
	}
	if thumbIn(&HTTPConfig{Request: "GET / HTTP/1.1\n", Response: "HTTP/1.1 204 No Content\n"}) {
		t.Error("short panel should not have a thumb")
	}
}

// The search toolbar sits under the code: a field filled with FieldBg.
func TestLightFooter(t *testing.T) {
	img, err := RenderHTTP(&HTTPConfig{Request: "GET / HTTP/1.1\n", Response: "HTTP/1.1 204 No Content\n"})
	if err != nil {
		t.Fatal(err)
	}
	ui := BurpLightTheme.UI
	top := img.Bounds().Dy() - lightFooterH
	if got := img.NRGBAAt(lightFooterFieldL+120, top+lightFooterH/2); got != ui.FieldBg {
		t.Errorf("search field = %v, want %v", got, ui.FieldBg)
	}
	if got := img.NRGBAAt(5, top); got != ui.TabBorder {
		t.Errorf("footer separator = %v, want %v", got, ui.TabBorder)
	}
}

// Burp shows a match count ("0 highlights") right of each editor's search
// field, and a retina capture of the footer shows it sitting there at the
// default panel width, so the renderer draws it and the field gives up
// width for it. (It used to be omitted on purpose; a recording that moves
// through the real chrome made the omission the more visible choice.)
func TestLightFooterShowsMatchCount(t *testing.T) {
	img, err := RenderHTTP(&HTTPConfig{Request: "GET / HTTP/1.1\n", Response: "HTTP/1.1 204 No Content\n"})
	if err != nil {
		t.Fatal(err)
	}
	ui := BurpLightTheme.UI
	b := img.Bounds()
	top := b.Dy() - lightFooterH
	div := -1
	for x := b.Dx() / 4; x < 3*b.Dx()/4 && div < 0; x++ {
		c := img.NRGBAAt(x, 1)
		full := c != ui.Bg
		for y := 1; y < b.Dy()-1 && full; y++ {
			full = img.NRGBAAt(x, y) == c
		}
		if full {
			div = x
		}
	}
	if div < 0 {
		t.Fatal("no panel divider")
	}
	// Ink from the count sits right of where the old full-width field ended.
	for _, panel := range [][2]int{{0, div}, {div + 1, b.Dx()}} {
		left, right := panel[0], panel[1]
		found := false
		for x := left + (right-left)*3/4; x < right && !found; x++ {
			for y := top + 20; y < top+lightFooterH-20 && !found; y++ {
				found = img.NRGBAAt(x, y) == ui.TabText
			}
		}
		if !found {
			t.Errorf("panel at %d: no match-count ink right of the search field", left)
		}
	}
}
