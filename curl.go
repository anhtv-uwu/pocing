package main

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andybalholm/brotli"
)

// The curl front end: turn a curl command line (typed after --, or pasted
// into a file with --from-file, where it usually arrives as a browser's
// "Copy as cURL") into a live capture — the exact raw request and response,
// binary bodies and all, appended as the next tab of a pocing bundle that
// `pocing video --bundle` can play back. The wait pocing measured on the
// wire becomes the step's delay_ms, so the video waits as long as the
// network really did.

type headerKV struct{ k, v string }

type curlOptions struct {
	method     string
	headers    []headerKV
	data       [][]byte
	dataJoin   bool // several -d parts, curl joins them with &
	user       string
	cookie     string
	ua         string
	referer    string
	insecure   bool
	follow     bool
	head       bool
	get        bool
	jsonBody   bool
	http11     bool
	compressed bool
	maxTime    float64 // seconds; 0 = default
	urls       []string
}

// tokenizeShell splits a pasted shell command into words the way the shells
// that produce "Copy as cURL" output would: single and double quotes,
// backslash escapes and line continuations, and $'…' ANSI-C quoting.
func tokenizeShell(s string) ([]string, error) {
	var toks []string
	var cur strings.Builder
	inTok := false
	flush := func() {
		if inTok {
			toks = append(toks, cur.String())
			cur.Reset()
			inTok = false
		}
	}
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
			i++
		case c == '\\':
			if i+1 < len(s) && s[i+1] == '\n' {
				i += 2 // line continuation
				continue
			}
			if i+1 >= len(s) {
				return nil, fmt.Errorf("trailing backslash")
			}
			inTok = true
			cur.WriteByte(s[i+1])
			i += 2
		case c == '\'':
			inTok = true
			i++
			for {
				j := strings.IndexByte(s[i:], '\'')
				if j < 0 {
					return nil, fmt.Errorf("unterminated single quote")
				}
				cur.WriteString(s[i : i+j])
				i += j + 1
				// The '\'' idiom: closing quote, escaped quote, reopen.
				if i+1 < len(s) && s[i] == '\\' && s[i+1] == '\'' {
					cur.WriteByte('\'')
					i += 2
					if i < len(s) && s[i] == '\'' {
						i++
						continue
					}
				}
				break
			}
		case c == '"':
			inTok = true
			i++
			for {
				if i >= len(s) {
					return nil, fmt.Errorf("unterminated double quote")
				}
				if s[i] == '"' {
					i++
					break
				}
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte(`"\$`+"`", s[i+1]) >= 0 {
					cur.WriteByte(s[i+1])
					i += 2
					continue
				}
				cur.WriteByte(s[i])
				i++
			}
		case c == '$' && i+1 < len(s) && s[i+1] == '\'':
			inTok = true
			i += 2
			for {
				if i >= len(s) {
					return nil, fmt.Errorf("unterminated $'…' quote")
				}
				if s[i] == '\'' {
					i++
					break
				}
				if s[i] == '\\' && i+1 < len(s) {
					switch s[i+1] {
					case 'n':
						cur.WriteByte('\n')
					case 't':
						cur.WriteByte('\t')
					case 'r':
						cur.WriteByte('\r')
					default:
						cur.WriteByte(s[i+1])
					}
					i += 2
					continue
				}
				cur.WriteByte(s[i])
				i++
			}
		default:
			inTok = true
			cur.WriteByte(c)
			i++
		}
	}
	flush()
	return toks, nil
}

// parseCurlArgs reads the curl flags pocing understands. Unknown flags are
// named in the error rather than silently dropped, because a capture made
// under different options than the user pasted is worse than no capture.
func parseCurlArgs(args []string) (*curlOptions, error) {
	o := &curlOptions{}
	// Kong's passthrough hands over the "--" separator itself; it separated
	// pocing's flags from curl's, and means nothing to curl here.
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) > 0 && (args[0] == "curl" || strings.HasSuffix(args[0], "/curl")) {
		args = args[1:]
	}
	next := func(i *int, flag, attached string) (string, error) {
		if attached != "" {
			return attached, nil
		}
		if *i+1 >= len(args) {
			return "", fmt.Errorf("curl flag %s needs a value", flag)
		}
		*i++
		return args[*i], nil
	}
	addData := func(v string) error {
		if strings.HasPrefix(v, "@") {
			b, err := os.ReadFile(v[1:])
			if err != nil {
				return err
			}
			o.data = append(o.data, b)
		} else {
			o.data = append(o.data, []byte(v))
		}
		if len(o.data) > 1 {
			o.dataJoin = true
		}
		return nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.urls = append(o.urls, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			o.urls = append(o.urls, a)
			continue
		}
		// A cluster of boolean short flags (-skL) expands in place.
		if !strings.HasPrefix(a, "--") && len(a) > 2 && !strings.Contains(a, "=") &&
			strings.Trim(a[1:], "skLSGviI") == "" {
			var expanded []string
			for _, ch := range a[1:] {
				expanded = append(expanded, "-"+string(ch))
			}
			args = append(append(append([]string{}, args[:i]...), expanded...), args[i+1:]...)
			i--
			continue
		}
		name, attached, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		// Short flags may carry their value stuck on: -XPOST, -H'X: y'.
		if !strings.HasPrefix(a, "--") && len(name) > 1 {
			attached = name[1:]
			name = name[:1]
		}
		switch name {
		case "X", "request":
			v, err := next(&i, a, attached)
			if err != nil {
				return nil, err
			}
			o.method = v
		case "H", "header":
			v, err := next(&i, a, attached)
			if err != nil {
				return nil, err
			}
			k, val, ok := strings.Cut(v, ":")
			if !ok {
				return nil, fmt.Errorf("-H %q: want 'Name: value'", v)
			}
			o.headers = append(o.headers, headerKV{strings.TrimSpace(k), strings.TrimSpace(val)})
		case "d", "data", "data-raw", "data-binary", "data-ascii", "data-urlencode":
			v, err := next(&i, a, attached)
			if err != nil {
				return nil, err
			}
			if err := addData(v); err != nil {
				return nil, err
			}
		case "json":
			o.jsonBody = true
			if attached != "" || (i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") && !strings.Contains(args[i+1], "://")) {
				v, err := next(&i, a, attached)
				if err != nil {
					return nil, err
				}
				if err := addData(v); err != nil {
					return nil, err
				}
			}
		case "u", "user":
			v, err := next(&i, a, attached)
			if err != nil {
				return nil, err
			}
			o.user = v
		case "b", "cookie":
			v, err := next(&i, a, attached)
			if err != nil {
				return nil, err
			}
			if strings.Contains(v, "=") {
				o.cookie = v // a cookie string; a file path would have no =
			} else {
				return nil, fmt.Errorf("-b %q: cookie files are not supported, paste the cookie string", v)
			}
		case "A", "user-agent":
			v, err := next(&i, a, attached)
			if err != nil {
				return nil, err
			}
			o.ua = v
		case "e", "referer":
			v, err := next(&i, a, attached)
			if err != nil {
				return nil, err
			}
			o.referer = v
		case "k", "insecure":
			o.insecure = true
		case "L", "location":
			o.follow = true
		case "I", "head":
			o.head = true
		case "G", "get":
			o.get = true
		case "http1.1":
			o.http11 = true
		case "compressed":
			o.compressed = true
		case "http2", "http2-prior-knowledge", "s", "silent", "S", "show-error", "i", "include", "v", "verbose":
			// Accepted and without effect on what is captured.
		case "max-time":
			v, err := next(&i, a, attached)
			if err != nil {
				return nil, err
			}
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, fmt.Errorf("--max-time %q: %w", v, err)
			}
			o.maxTime = f
		case "o", "output", "O", "remote-name":
			return nil, fmt.Errorf("curl flag -o writes the body to a file; pocing captures it into the bundle instead, drop %s", a)
		default:
			return nil, fmt.Errorf("unsupported curl flag %q (pocing understands -X -H -d --json -u -b -A -e -k -L -I -G --compressed --max-time)", a)
		}
	}
	if len(o.urls) == 0 {
		return nil, fmt.Errorf("no URL in the curl command")
	}
	return o, nil
}

// captured is one exchange as Burp would show it, plus how long it took.
type captured struct {
	request  []byte
	response []byte
	status   string
	url      string
	ms       int
}

func (o *curlOptions) body() []byte {
	if len(o.data) == 0 {
		return nil
	}
	sep := []byte{}
	if o.dataJoin {
		sep = []byte("&")
	}
	return bytes.Join(o.data, sep)
}

// capture performs the command and records every exchange — one per URL,
// plus one per redirect hop when following. The request text is composed
// the way Burp lists a curl request (Host first, then curl's own headers,
// then the user's), with the protocol the server actually answered in.
func captureCurl(o *curlOptions) ([]captured, error) {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		// The transport must not add or undo compression on its own;
		// dumpCurlResponse decodes Content-Encoding explicitly, the
		// way Burp's message editor displays a response decoded.
		DisableCompression: true,
		ForceAttemptHTTP2:  !o.http11,
	}
	if o.insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	timeout := 30 * time.Second
	if o.maxTime > 0 {
		timeout = time.Duration(o.maxTime * float64(time.Second))
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // hops are handled below, one capture each
		},
	}

	var out []captured
	for _, raw := range o.urls {
		u, err := url.Parse(raw)
		if err != nil {
			return out, err
		}
		if u.Scheme == "" {
			u.Scheme = "https"
		}
		method := o.method
		body := o.body()
		switch {
		case o.head:
			method = http.MethodHead
		case method == "" && body != nil && !o.get:
			method = http.MethodPost
		case method == "":
			method = http.MethodGet
		}
		if o.get && body != nil {
			sep := "?"
			if u.RawQuery != "" {
				sep = "&"
			}
			u.RawQuery += sepStr(u.RawQuery, sep) + string(body)
			body = nil
			if o.method == "" {
				method = http.MethodGet
			}
		}
		for hop := 0; hop <= 10; hop++ {
			req, err := http.NewRequest(method, u.String(), bytes.NewReader(body))
			if err != nil {
				return out, err
			}
			if body == nil {
				req.Body = nil
			}
			for _, h := range o.headers {
				if strings.EqualFold(h.k, "Host") {
					req.Host = h.v
					continue
				}
				req.Header.Add(h.k, h.v)
			}
			if o.ua != "" {
				req.Header.Set("User-Agent", o.ua)
			} else if req.Header.Get("User-Agent") == "" {
				req.Header.Set("User-Agent", "curl/8.5.0")
			}
			if req.Header.Get("Accept") == "" && !o.jsonBody {
				req.Header.Set("Accept", "*/*")
			}
			if o.compressed && req.Header.Get("Accept-Encoding") == "" {
				// Only offer encodings the capture can decode again.
				req.Header.Set("Accept-Encoding", "gzip, deflate, br")
			}
			if o.jsonBody {
				if req.Header.Get("Content-Type") == "" {
					req.Header.Set("Content-Type", "application/json")
				}
				if req.Header.Get("Accept") == "" {
					req.Header.Set("Accept", "application/json")
				}
			}
			if body != nil && req.Header.Get("Content-Type") == "" {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			if o.user != "" && req.Header.Get("Authorization") == "" {
				req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(o.user)))
			}
			if o.cookie != "" && req.Header.Get("Cookie") == "" {
				req.Header.Set("Cookie", o.cookie)
			}
			if o.referer != "" && req.Header.Get("Referer") == "" {
				req.Header.Set("Referer", o.referer)
			}

			start := time.Now()
			resp, err := client.Do(req)
			if err != nil {
				return out, err
			}
			resBytes, err := dumpCurlResponse(resp)
			if err != nil {
				return out, err
			}
			elapsed := max(int(time.Since(start).Milliseconds()), 1)
			proto := resp.Proto
			if proto == "HTTP/2.0" {
				proto = "HTTP/2"
			}
			out = append(out, captured{
				request:  dumpCurlRequest(req, o, proto, body),
				response: resBytes,
				status:   resp.Status,
				url:      u.String(),
				ms:       elapsed,
			})

			loc := resp.Header.Get("Location")
			if !o.follow || loc == "" || resp.StatusCode < 300 || resp.StatusCode > 399 || hop == 10 {
				break
			}
			next, err := u.Parse(loc)
			if err != nil {
				return out, err
			}
			u = next
			if resp.StatusCode == 303 || ((resp.StatusCode == 301 || resp.StatusCode == 302) && method == http.MethodPost) {
				method, body = http.MethodGet, nil
			}
		}
	}
	return out, nil
}

func sepStr(rawQuery, sep string) string {
	if rawQuery == "" {
		return ""
	}
	return sep
}

// dumpCurlResponse renders the response as Burp lists one it received: the
// body de-chunked (Go's transport already decoded the framing) and with
// any Content-Encoding decoded — Burp's message editor shows a gzipped
// page as readable text, never as wire bytes — under its real
// Content-Length, instead of the chunk-size lines a literal re-dump of
// the wire bytes would leave in the middle of the evidence.
func dumpCurlResponse(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	decoded := false
	if len(body) > 0 {
		if plain, ok := decodeContentEncoding(resp.Header, body); ok {
			body, decoded = plain, true
		}
	}
	proto := resp.Proto
	if proto == "HTTP/2.0" {
		proto = "HTTP/2"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\r\n", proto, resp.Status)
	keys := make([]string, 0, len(resp.Header))
	for k := range resp.Header {
		if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Transfer-Encoding") {
			continue
		}
		if decoded && strings.EqualFold(k, "Content-Encoding") {
			continue // the body below is no longer under that encoding
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range resp.Header[k] {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	if resp.Request == nil || resp.Request.Method != http.MethodHead {
		fmt.Fprintf(&b, "Content-Length: %d\r\n", len(body))
	} else if cl := resp.Header.Get("Content-Length"); cl != "" {
		fmt.Fprintf(&b, "Content-Length: %s\r\n", cl)
	}
	b.WriteString("\r\n")
	return append([]byte(b.String()), body...), nil
}

// dumpCurlRequest renders the request as Burp would list it.
func dumpCurlRequest(req *http.Request, o *curlOptions, proto string, body []byte) []byte {
	var b strings.Builder
	uri := req.URL.RequestURI()
	fmt.Fprintf(&b, "%s %s %s\r\n", req.Method, uri, proto)
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	fmt.Fprintf(&b, "Host: %s\r\n", host)
	seen := map[string]bool{"host": true}
	write := func(k, v string) {
		fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		seen[strings.ToLower(k)] = true
	}
	if ua := req.Header.Get("User-Agent"); ua != "" {
		write("User-Agent", ua)
	}
	if ac := req.Header.Get("Accept"); ac != "" {
		write("Accept", ac)
	}
	if ae := req.Header.Get("Accept-Encoding"); ae != "" {
		write("Accept-Encoding", ae)
	}
	for _, h := range o.headers {
		if seen[strings.ToLower(h.k)] {
			continue
		}
		write(h.k, h.v)
	}
	for _, k := range []string{"Authorization", "Cookie", "Referer", "Content-Type"} {
		if !seen[strings.ToLower(k)] {
			if v := req.Header.Get(k); v != "" {
				write(k, v)
			}
		}
	}
	if body != nil {
		fmt.Fprintf(&b, "Content-Length: %d\r\n", len(body))
	}
	b.WriteString("\r\n")
	return append([]byte(b.String()), body...)
}

// decodeContentEncoding undoes a response's Content-Encoding layers
// (gzip, deflate, brotli). Every layer must decode — an encoding pocing
// cannot undo, or bytes that do not decode, keep the body exactly as it
// arrived rather than half-decoded.
func decodeContentEncoding(h http.Header, body []byte) ([]byte, bool) {
	var encs []string
	for _, v := range h.Values("Content-Encoding") {
		for _, e := range strings.Split(v, ",") {
			if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
				encs = append(encs, e)
			}
		}
	}
	out, changed := body, false
	for i := len(encs) - 1; i >= 0; i-- { // encodings apply in listed order
		plain, ok := decodeOneEncoding(encs[i], out)
		if !ok {
			return body, false
		}
		if encs[i] != "identity" {
			changed = true
		}
		out = plain
	}
	return out, changed
}

func decodeOneEncoding(enc string, b []byte) ([]byte, bool) {
	var r io.Reader
	switch enc {
	case "identity":
		return b, true
	case "gzip", "x-gzip":
		gr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return b, false
		}
		defer gr.Close()
		r = gr
	case "deflate":
		// The spec says zlib wrapping; plenty of servers send raw DEFLATE.
		if zr, err := zlib.NewReader(bytes.NewReader(b)); err == nil {
			plain, err := io.ReadAll(zr)
			zr.Close()
			if err == nil {
				return plain, true
			}
		}
		r = flate.NewReader(bytes.NewReader(b))
	case "br":
		r = brotli.NewReader(bytes.NewReader(b))
	default:
		return b, false
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		return b, false
	}
	return plain, true
}
