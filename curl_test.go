package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
