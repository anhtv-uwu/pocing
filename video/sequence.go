// Package video turns a chain of HTTP request/response captures into a
// screen-recording-style animation of Burp Suite's Repeater (light theme):
// a cursor clicks each Repeater tab, clicks Send, waits a human-plausible
// network delay, and the response lands in one go.
package video

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// StepSpec points at one Repeater tab's capture files.
type StepSpec struct {
	Name         string `json:"name"` // tab label; numbered 1, 2, ... when empty
	RequestPath  string `json:"request"`
	ResponsePath string `json:"response"`
	DelayMs      int    `json:"delay_ms"` // network wait for this step; 0 = random
	NR           string `json:"nr"`       // request line range to show, like pocing http --nr
	NS           string `json:"ns"`       // response line range to show
	ScrollR      int    `json:"scroll_r"` // request line the view starts at
	ScrollS      int    `json:"scroll_s"` // response line the view starts at
}

type manifest struct {
	Steps []StepSpec `json:"steps"`
}

// LoadManifest reads a JSON sequence file. Capture paths inside it are
// resolved relative to the manifest's own directory, so a sequence folder
// can be moved as a unit.
func LoadManifest(path string) ([]StepSpec, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var mf manifest
	if err := json.Unmarshal(b, &mf); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(mf.Steps) == 0 {
		return nil, fmt.Errorf("%s: no steps", path)
	}
	dir := filepath.Dir(path)
	for i := range mf.Steps {
		s := &mf.Steps[i]
		if s.RequestPath == "" || s.ResponsePath == "" {
			return nil, fmt.Errorf("%s: step %d needs \"request\" and \"response\"", path, i+1)
		}
		if !filepath.IsAbs(s.RequestPath) {
			s.RequestPath = filepath.Join(dir, s.RequestPath)
		}
		if !filepath.IsAbs(s.ResponsePath) {
			s.ResponsePath = filepath.Join(dir, s.ResponsePath)
		}
	}
	return mf.Steps, nil
}

// LoadDir pairs capture files in a directory. Two namings are recognised:
//
//	01-request.http + 01-response.http
//	request-01.http + response-01.http
//
// Steps are ordered by their shared prefix, so 01 runs before 02.
func LoadDir(dir string) ([]StepSpec, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	reqs := map[string]string{}
	ress := map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		switch {
		case strings.HasSuffix(lower, "-request.http"):
			reqs[name[:len(name)-len("-request.http")]] = name
		case strings.HasSuffix(lower, "-response.http"):
			ress[name[:len(name)-len("-response.http")]] = name
		case strings.HasPrefix(lower, "request-") && strings.HasSuffix(lower, ".http"):
			reqs[name[len("request-"):len(name)-len(".http")]] = name
		case strings.HasPrefix(lower, "response-") && strings.HasSuffix(lower, ".http"):
			ress[name[len("response-"):len(name)-len(".http")]] = name
		}
	}
	keys := make([]string, 0, len(reqs))
	for k := range reqs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var steps []StepSpec
	for _, k := range keys {
		res, ok := ress[k]
		if !ok {
			return nil, fmt.Errorf("%s: %s has no matching response file", dir, reqs[k])
		}
		steps = append(steps, StepSpec{
			RequestPath:  filepath.Join(dir, reqs[k]),
			ResponsePath: filepath.Join(dir, res),
		})
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("%s: no capture pairs (want 01-request.http/01-response.http)", dir)
	}
	return steps, nil
}

// ParsePairs turns repeatable "request,response" values into steps.
func ParsePairs(pairs []string) ([]StepSpec, error) {
	var steps []StepSpec
	for _, p := range pairs {
		req, res, ok := strings.Cut(p, ",")
		if !ok || strings.TrimSpace(req) == "" || strings.TrimSpace(res) == "" {
			return nil, fmt.Errorf("--pair %q: want request,response", p)
		}
		steps = append(steps, StepSpec{RequestPath: strings.TrimSpace(req), ResponsePath: strings.TrimSpace(res)})
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("no --pair given")
	}
	return steps, nil
}
