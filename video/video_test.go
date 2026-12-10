package video

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCursorPolygon(t *testing.T) {
	inside := [][2]float64{{2, 5}, {3, 9}, {7.5, 16}, {6, 11}}
	for _, p := range inside {
		if !pointInPoly(p[0], p[1], cursorPoly) {
			t.Errorf("%v should be inside the arrow", p)
		}
	}
	outside := [][2]float64{{12, 5}, {11, 18}, {-1, 4}, {3, 19}}
	for _, p := range outside {
		if pointInPoly(p[0], p[1], cursorPoly) {
			t.Errorf("%v should be outside the arrow", p)
		}
	}
	// Every edge must be reachable: distance to the left edge x=0 is |x|.
	if d := distToPoly(-2, 8, cursorPoly); d < 1.9 || d > 2.1 {
		t.Errorf("distToPoly left edge = %v, want about 2", d)
	}
}

func TestDrawCursorOnGrey(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 120, 120))
	grey := color.NRGBA{0x80, 0x80, 0x80, 0xff}
	for y := 0; y < 120; y++ {
		for x := 0; x < 120; x++ {
			img.SetNRGBA(x, y, grey)
		}
	}
	drawCursor(img, 20, 20, 60, false)
	// Interior (a third down the arrow) is black, far corner stays grey.
	if c := img.NRGBAAt(26, 42); c.R > 60 || c.G > 60 {
		t.Errorf("cursor interior = %v, want black", c)
	}
	if c := img.NRGBAAt(110, 110); c != grey {
		t.Errorf("far pixel changed to %v", c)
	}
	// Just outside the left edge runs the white outline.
	white := false
	for y := 25; y < 70 && !white; y++ {
		c := img.NRGBAAt(19, y)
		white = c.R > 200 && c.G > 200
	}
	if !white {
		t.Error("cursor has no white outline")
	}
	// The tail exists below the notch: black around 78% height.
	if c := img.NRGBAAt(42, 66); c.R > 80 {
		t.Errorf("cursor tail pixel = %v, want dark", c)
	}
}

func testSteps() []Step {
	return []Step{
		{Request: "GET /a HTTP/1.1\nHost: example.com\n\n",
			Response: "HTTP/1.1 200 OK\nContent-Type: text/plain\n\nhello"},
		{Request: "GET /b HTTP/1.1\nHost: example.com\n\n",
			Response: "HTTP/1.1 404 Not Found\nContent-Type: text/plain\n\nnope"},
	}
}

func TestGenerateDeterministicGIF(t *testing.T) {
	run := func() (Stats, []byte) {
		var buf bytes.Buffer
		enc := NewGIFEncoder(&buf, 10)
		stats, err := Generate(enc, testSteps(), Config{
			FPS: 10, Seed: 7, Scale: 0.25, Speed: 8,
			MinDelay: 300 * time.Millisecond, MaxDelay: 600 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := enc.Close(); err != nil {
			t.Fatal(err)
		}
		return stats, buf.Bytes()
	}
	s1, b1 := run()
	s2, _ := run()
	if s1.Frames != s2.Frames || len(s1.Delays) != 2 || s1.Delays[0] != s2.Delays[0] {
		t.Errorf("same seed, different playback: %+v vs %+v", s1, s2)
	}
	if s1.Frames < 20 {
		t.Errorf("only %d frames for two steps", s1.Frames)
	}
	g, err := gif.DecodeAll(bytes.NewReader(b1))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Image) < 5 {
		t.Errorf("GIF holds %d stored frames", len(g.Image))
	}
	if g.Config.Width != s1.Width || g.Config.Height != s1.Height {
		t.Errorf("GIF size %dx%d, stats say %dx%d", g.Config.Width, g.Config.Height, s1.Width, s1.Height)
	}
}

// A message taller than the view must be scrolled through: more frames
// than the same performance with scrolling off, and (via the deterministic
// seed) the same frames again on a replay.
func TestGenerateScrollsLongMessages(t *testing.T) {
	long := "HTTP/1.1 200 OK\nContent-Type: text/plain\n\n"
	for i := 1; i <= 80; i++ {
		long += "response line with some text to read\n"
	}
	steps := []Step{{Request: "GET / HTTP/1.1\nHost: x\n\n", Response: long}}
	run := func(noScroll bool) Stats {
		enc := NewGIFEncoder(io.Discard, 30)
		stats, err := Generate(enc, steps, Config{FPS: 30, Seed: 11, Scale: 0.25, Speed: 4, NoScroll: noScroll})
		if err != nil {
			t.Fatal(err)
		}
		if err := enc.Close(); err != nil {
			t.Fatal(err)
		}
		return stats
	}
	scrolled, plain := run(false), run(true)
	if scrolled.Frames <= plain.Frames {
		t.Fatalf("scrolling made no difference: %d frames vs %d without", scrolled.Frames, plain.Frames)
	}
	if again := run(false); again.Frames != scrolled.Frames {
		t.Fatalf("same seed scrolled differently: %d vs %d frames", again.Frames, scrolled.Frames)
	}
}

func TestGIFEncoderFoldsStillTicks(t *testing.T) {
	var buf bytes.Buffer
	enc := NewGIFEncoder(&buf, 10)
	img := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for i := 0; i < 5; i++ {
		if err := enc.AddFrame(img); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	g, err := gif.DecodeAll(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Image) != 1 || g.Delay[0] < 40 {
		t.Errorf("5 still ticks became %d frames with delays %v", len(g.Image), g.Delay)
	}
}

func TestLoadSequences(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"02-request.http", "02-response.http", "01-request.http", "01-response.http"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	steps, err := LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 || filepath.Base(steps[0].RequestPath) != "01-request.http" {
		t.Fatalf("dir order wrong: %+v", steps)
	}

	mf := filepath.Join(dir, "seq.json")
	if err := os.WriteFile(mf, []byte(`{"steps":[{"name":"login","request":"01-request.http","response":"01-response.http","delay_ms":800}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	steps, err = LoadManifest(mf)
	if err != nil {
		t.Fatal(err)
	}
	if steps[0].Name != "login" || steps[0].DelayMs != 800 || steps[0].RequestPath != filepath.Join(dir, "01-request.http") {
		t.Fatalf("manifest step wrong: %+v", steps[0])
	}

	if _, err := ParsePairs([]string{"onlyone"}); err == nil {
		t.Error("a pair without a comma should fail")
	}
	pairs, err := ParsePairs([]string{"a.http,b.http"})
	if err != nil || pairs[0].ResponsePath != "b.http" {
		t.Fatalf("pairs: %v %+v", err, pairs)
	}
	// An unpaired request in a folder is a mistake worth naming.
	if err := os.WriteFile(filepath.Join(dir, "03-request.http"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDir(dir); err == nil {
		t.Error("unpaired request should fail")
	}
}
