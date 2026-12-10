package render

import (
	"fmt"
	"image"
	"strings"
	"testing"
)

func TestRepeaterGeometry(t *testing.T) {
	tabs := []string{"1", "2", "3"}
	g, err := RepeaterGeometry(tabs, 2442)
	if err != nil {
		t.Fatal(err)
	}
	if g.Height != repChromeH || len(g.Tabs) != 3 {
		t.Fatalf("geom = %+v", g)
	}
	for i := 1; i < len(g.Tabs); i++ {
		if g.Tabs[i].Min.X < g.Tabs[i-1].Max.X {
			t.Fatalf("tabs overlap: %v %v", g.Tabs[i-1], g.Tabs[i])
		}
	}
	if g.Send.Min.Y < repTabRowH || g.Send.Max.Y > repChromeH {
		t.Fatalf("send outside chrome: %v", g.Send)
	}
	if g.Send.Max.X >= g.Cancel.Min.X {
		t.Fatalf("send/cancel overlap: %v %v", g.Send, g.Cancel)
	}
}

// TestRepeaterGeometryMeasured pins the chrome to the capture it was
// measured from (1x values doubled): 46px tabs for one digit, 53px for
// two, a 65px Send, an 84px Cancel, tabs 26px tall starting 12px down.
func TestRepeaterGeometryMeasured(t *testing.T) {
	g, err := RepeaterGeometry([]string{"1", "11"}, 2442)
	if err != nil {
		t.Fatal(err)
	}
	near := func(name string, got, want int) {
		if got < want-8 || got > want+8 {
			t.Errorf("%s = %d, want about %d", name, got, want)
		}
	}
	near("one-digit tab width", g.Tabs[0].Dx(), 92)
	near("two-digit tab width", g.Tabs[1].Dx(), 106)
	near("tab top", g.Tabs[0].Min.Y, 20)
	near("tab height", g.Tabs[0].Dy(), 52)
	near("Send width", g.Send.Dx(), 130)
	near("Cancel width", g.Cancel.Dx(), 168)
	near("button height", g.Send.Dy(), 48)
	gear := g.gearRect()
	if gear.Min.X <= g.Send.Max.X || gear.Max.X >= g.Cancel.Min.X || gear.Dx() != 48 {
		t.Errorf("gear button %v should sit 48px wide between Send and Cancel", gear)
	}
}

func TestComposeRepeaterAndEmptyResponse(t *testing.T) {
	panels, err := RenderHTTP(&HTTPConfig{
		Request:  "GET / HTTP/1.1\nHost: example.com\n\n",
		Response: "",
	})
	if err != nil {
		t.Fatalf("empty response render: %v", err)
	}
	st := NewRepeaterState([]string{"1", "2"}, 1)
	out, g, err := ComposeRepeater(panels, st)
	if err != nil {
		t.Fatal(err)
	}
	if out.Bounds().Dy() != panels.Bounds().Dy()+g.Height {
		t.Fatalf("height = %d, want panels+chrome", out.Bounds().Dy())
	}
	// The active tab carries the orange underline.
	tab := g.Tabs[1]
	found := false
	for x := tab.Min.X; x < tab.Max.X && !found; x++ {
		c := out.NRGBAAt(x, tab.Max.Y-2)
		found = c.R == 0xff && c.G == 0x66 && c.B == 0x33
	}
	if !found {
		t.Fatal("active tab has no orange underline")
	}
	// BurpLaf gives a pressed primary button its normal face; the visible
	// change around a click is the hover colour arriving and leaving.
	cx, cy := (g.Send.Min.X+g.Send.Max.X)/2, g.Send.Min.Y+6
	pressed := st
	pressed.PressedSend = true
	out2, _, err := ComposeRepeater(panels, pressed)
	if err != nil {
		t.Fatal(err)
	}
	if out.NRGBAAt(cx, cy) != out2.NRGBAAt(cx, cy) {
		t.Fatal("pressed Send should keep Button.primary's normal background")
	}
	hover := st
	hover.HoverSend = true
	out3, _, err := ComposeRepeater(panels, hover)
	if err != nil {
		t.Fatal(err)
	}
	if out.NRGBAAt(cx, cy) == out3.NRGBAAt(cx, cy) {
		t.Fatal("hovered Send should darken to primary[1]")
	}
	// While sending, Send disables to grey.
	sending := st
	sending.Sending = true
	out4, _, err := ComposeRepeater(panels, sending)
	if err != nil {
		t.Fatal(err)
	}
	if c := out4.NRGBAAt(cx, cy); c.R != 0xdf || c.G != 0xdf || c.B != 0xdf {
		t.Fatalf("sending Send = %v, want disabled mono[4] grey", c)
	}
	_ = image.Point{}
}

func TestScrollLineAndVisualRows(t *testing.T) {
	var body strings.Builder
	body.WriteString("HTTP/1.1 200 OK\nContent-Type: text/plain\n\n")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&body, "line %d\n", i)
	}
	cfg := &HTTPConfig{Request: "GET / HTTP/1.1\nHost: a\n\n", Response: body.String()}
	_, resRows, err := HTTPVisualRows(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if resRows < 60 {
		t.Fatalf("visual rows = %d, want the whole 60+ line body", resRows)
	}
	top, err := RenderHTTP(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ResponseScroll = 40
	scrolled, err := RenderHTTP(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if top.Bounds() != scrolled.Bounds() {
		t.Fatalf("scrolled size %v differs from top %v", scrolled.Bounds(), top.Bounds())
	}
	diff := 0
	for i := range top.Pix {
		if top.Pix[i] != scrolled.Pix[i] {
			diff++
		}
	}
	if diff == 0 {
		t.Fatal("scrolling to line 40 changed nothing")
	}
}

func TestHTTPMinHeightPadsPanels(t *testing.T) {
	short, err := RenderHTTP(&HTTPConfig{
		Request: "GET / HTTP/1.1\nHost: a\n\n", Response: "HTTP/1.1 200 OK\n\nok",
	})
	if err != nil {
		t.Fatal(err)
	}
	tall, err := RenderHTTP(&HTTPConfig{
		Request: "GET / HTTP/1.1\nHost: a\n\n", Response: "HTTP/1.1 200 OK\n\nok",
		MinHeight: short.Bounds().Dy() + 200,
	})
	if err != nil {
		t.Fatal(err)
	}
	if tall.Bounds().Dy() != short.Bounds().Dy()+200 {
		t.Fatalf("MinHeight: got %d want %d", tall.Bounds().Dy(), short.Bounds().Dy()+200)
	}
}
