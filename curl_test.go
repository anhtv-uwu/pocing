package main

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
)

func TestTokenizeShell(t *testing.T) {
	in := "curl 'https://x.test/a b' \\\n  -H 'Accept: */*' --data-raw $'a\\nb' -H \"X-Q: \\\"v\\\"\""
	got, err := tokenizeShell(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"curl", "https://x.test/a b", "-H", "Accept: */*", "--data-raw", "a\nb", "-H", `X-Q: "v"`}
	if len(got) != len(want) {
		t.Fatalf("tokens %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("token %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestParseCurlArgsAfterSeparator(t *testing.T) {
	// Kong hands the "--" separator itself over; flags after the URL are
	// still curl flags, not more URLs.
	o, err := parseCurlArgs([]string{"--", "https://api.test/v1", "-H", "Accept: application/json", "--json", `{"a":1}`})
	if err != nil {
		t.Fatal(err)
	}
	if len(o.urls) != 1 || len(o.headers) != 1 || !o.jsonBody || string(o.body()) != `{"a":1}` {
		t.Fatalf("args after -- misread: %+v urls=%v body=%q", o, o.urls, o.body())
	}
}

func TestParseCurlArgs(t *testing.T) {
	o, err := parseCurlArgs([]string{"curl", "-skL", "-XPOST", "https://api.test/v1", "-H", "X-A: 1", "-d", "a=1", "-d", "b=2", "-u", "me:pw"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.insecure || !o.follow || o.method != "POST" || o.user != "me:pw" {
		t.Fatalf("options wrong: %+v", o)
	}
	if got := string(o.body()); got != "a=1&b=2" {
		t.Fatalf("joined body = %q", got)
	}
	if _, err := parseCurlArgs([]string{"--frobnicate", "https://x.test"}); err == nil {
		t.Fatal("unknown flag should be named, not dropped")
	}
	if _, err := parseCurlArgs([]string{"-H", "X: y"}); err == nil {
		t.Fatal("missing URL should fail")
	}
}

func TestCaptureCurlAgainstServer(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"method":%q}`, r.Method)
	})
	mux.HandleFunc("/jump", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/echo", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	o, err := parseCurlArgs([]string{srv.URL + "/echo", "-H", "X-Test: yes", "--json", `{"a":1}`})
	if err != nil {
		t.Fatal(err)
	}
	caps, err := captureCurl(o)
	if err != nil {
		t.Fatal(err)
	}
	if len(caps) != 1 {
		t.Fatalf("captures = %d", len(caps))
	}
	req := string(caps[0].request)
	for _, want := range []string{"POST /echo HTTP/1.1", "X-Test: yes", "Content-Type: application/json", `{"a":1}`} {
		if !strings.Contains(req, want) {
			t.Errorf("request missing %q:\n%s", want, req)
		}
	}
	if res := string(caps[0].response); !strings.Contains(res, "200 OK") || !strings.Contains(res, `"method":"POST"`) {
		t.Errorf("response wrong:\n%s", res)
	}
	if caps[0].ms < 1 {
		t.Errorf("elapsed = %dms", caps[0].ms)
	}

	// Without -L the redirect is the capture; with it, both hops are.
	o, _ = parseCurlArgs([]string{srv.URL + "/jump"})
	caps, err = captureCurl(o)
	if err != nil || len(caps) != 1 || !strings.Contains(caps[0].status, "302") {
		t.Fatalf("no-follow: %v %+v", err, caps)
	}
	o, _ = parseCurlArgs([]string{"-L", srv.URL + "/jump"})
	caps, err = captureCurl(o)
	if err != nil || len(caps) != 2 || !strings.Contains(caps[1].status, "200") {
		t.Fatalf("follow: %v, %d captures", err, len(caps))
	}
}

func compressedBytes(t *testing.T, enc string, plain []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	switch enc {
	case "gzip":
		w := gzip.NewWriter(&buf)
		if _, err := w.Write(plain); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	case "deflate":
		w := zlib.NewWriter(&buf)
		if _, err := w.Write(plain); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	case "br":
		w := brotli.NewWriter(&buf)
		if _, err := w.Write(plain); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

// Burp's message editor shows an encoded response decoded, so a capture
// must carry the readable body (and drop the Content-Encoding it no
// longer sits under), while an encoding pocing cannot undo stays raw.
func TestCaptureCurlDecodesContentEncoding(t *testing.T) {
	plain := []byte(`{"hello":"world"}`)
	mux := http.NewServeMux()
	for _, enc := range []string{"gzip", "deflate", "br"} {
		enc := enc
		mux.HandleFunc("/"+enc, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", enc)
			w.Write(compressedBytes(t, enc, plain))
		})
	}
	mux.HandleFunc("/zstd", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "zstd")
		w.Write([]byte("not really zstd"))
	})
	mux.HandleFunc("/offer", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Saw-Accept-Encoding", r.Header.Get("Accept-Encoding"))
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(compressedBytes(t, "gzip", plain))
			return
		}
		w.Write(plain)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, enc := range []string{"gzip", "deflate", "br"} {
		o, err := parseCurlArgs([]string{srv.URL + "/" + enc})
		if err != nil {
			t.Fatal(err)
		}
		caps, err := captureCurl(o)
		if err != nil || len(caps) != 1 {
			t.Fatalf("%s: %v, %d captures", enc, err, len(caps))
		}
		res := string(caps[0].response)
		if !strings.Contains(res, string(plain)) {
			t.Errorf("%s: body not decoded:\n%q", enc, res)
		}
		if strings.Contains(res, "Content-Encoding") {
			t.Errorf("%s: decoded body still claims its encoding:\n%s", enc, res)
		}
		if want := fmt.Sprintf("Content-Length: %d", len(plain)); !strings.Contains(res, want) {
			t.Errorf("%s: response missing %q:\n%s", enc, want, res)
		}
	}

	o, _ := parseCurlArgs([]string{srv.URL + "/zstd"})
	caps, err := captureCurl(o)
	if err != nil || len(caps) != 1 {
		t.Fatalf("zstd: %v, %d captures", err, len(caps))
	}
	if res := string(caps[0].response); !strings.Contains(res, "Content-Encoding: zstd") || !strings.Contains(res, "not really zstd") {
		t.Errorf("undecodable encoding should stay raw with its header:\n%s", res)
	}

	o, err = parseCurlArgs([]string{"--compressed", srv.URL + "/offer"})
	if err != nil {
		t.Fatal(err)
	}
	caps, err = captureCurl(o)
	if err != nil || len(caps) != 1 {
		t.Fatalf("compressed: %v, %d captures", err, len(caps))
	}
	if req := string(caps[0].request); !strings.Contains(req, "Accept-Encoding: gzip, deflate, br") {
		t.Errorf("--compressed offered nothing:\n%s", req)
	}
	if res := string(caps[0].response); !strings.Contains(res, string(plain)) || strings.Contains(res, "Content-Encoding") {
		t.Errorf("--compressed response not decoded:\n%q", res)
	}
}
