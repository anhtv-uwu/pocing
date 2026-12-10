package video

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestBundleRoundTripBinary(t *testing.T) {
	p := filepath.Join(t.TempDir(), "chain.poc.zip")
	steps := []BundleStep{
		{StepSpec: StepSpec{Name: "login", DelayMs: 123}, Request: []byte("POST / HTTP/1.1\r\n\r\n{}"), Response: []byte("HTTP/1.1 200 OK\r\n\r\n\x00\x01\xffbin")},
		{Request: []byte("GET / HTTP/1.1\r\n\r\n"), Response: []byte("HTTP/1.1 204 No Content\r\n\r\n")},
	}
	if err := WriteBundle(p, steps); err != nil {
		t.Fatal(err)
	}
	got, err := LoadBundle(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "login" || got[0].DelayMs != 123 {
		t.Fatalf("bundle steps wrong: %+v", got)
	}
	if !bytes.Equal([]byte(got[0].Response), steps[0].Response) {
		t.Fatalf("binary body mangled: %q vs %q", got[0].Response, steps[0].Response)
	}
	n, err := AppendBundle(p, []BundleStep{{Request: []byte("GET /x HTTP/1.1"), Response: []byte("HTTP/1.1 200 OK")}})
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("append reported %d steps, want 3", n)
	}
	got, err = LoadBundle(p)
	if err != nil || len(got) != 3 {
		t.Fatalf("after append: %v, %d steps", err, len(got))
	}
}
