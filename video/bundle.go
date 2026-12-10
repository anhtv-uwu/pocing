package video

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
)

// A bundle is one compressed file holding a whole sequence: a zip with a
// manifest.json (the same step fields as a folder sequence) and the raw
// capture files it names, byte for byte — binary bodies survive, where a
// text round trip would mangle them. `pocing curl` writes bundles;
// `pocing video --bundle` plays them.

// BundleStep is one captured exchange with its raw bytes still attached.
type BundleStep struct {
	StepSpec
	Request  []byte
	Response []byte
}

func bundleBytes(steps []BundleStep) ([]byte, error) {
	mf := manifest{Steps: make([]StepSpec, len(steps))}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i, s := range steps {
		reqName := fmt.Sprintf("%02d-request.http", i+1)
		resName := fmt.Sprintf("%02d-response.http", i+1)
		spec := s.StepSpec
		spec.RequestPath, spec.ResponsePath = reqName, resName
		mf.Steps[i] = spec
		for _, f := range []struct {
			name string
			data []byte
		}{{reqName, s.Request}, {resName, s.Response}} {
			w, err := zw.Create(f.name)
			if err != nil {
				return nil, err
			}
			if _, err := w.Write(f.data); err != nil {
				return nil, err
			}
		}
	}
	mb, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return nil, err
	}
	w, err := zw.Create("manifest.json")
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(mb); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteBundle writes steps as a bundle, replacing any file at path. The
// write goes to a sibling temp file first, so a failed run never leaves a
// truncated bundle where a good one was.
func WriteBundle(path string, steps []BundleStep) error {
	if len(steps) == 0 {
		return fmt.Errorf("no steps to bundle")
	}
	b, err := bundleBytes(steps)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pocing-*.zip")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}

// readBundle loads a bundle's steps with their raw bytes.
func readBundle(p string) ([]BundleStep, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[path.Clean(f.Name)] = f
	}
	read := func(name string) ([]byte, error) {
		f, ok := files[path.Clean(name)]
		if !ok {
			return nil, fmt.Errorf("%s: bundle is missing %q", p, name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}
	mb, err := read("manifest.json")
	if err != nil {
		return nil, err
	}
	var mf manifest
	if err := json.Unmarshal(mb, &mf); err != nil {
		return nil, fmt.Errorf("parse %s manifest: %w", p, err)
	}
	if len(mf.Steps) == 0 {
		return nil, fmt.Errorf("%s: no steps", p)
	}
	steps := make([]BundleStep, len(mf.Steps))
	for i, spec := range mf.Steps {
		req, err := read(spec.RequestPath)
		if err != nil {
			return nil, err
		}
		res, err := read(spec.ResponsePath)
		if err != nil {
			return nil, err
		}
		steps[i] = BundleStep{StepSpec: spec, Request: req, Response: res}
	}
	return steps, nil
}

// AppendBundle adds steps to the bundle at path, creating it when missing,
// and reports the total step count after the append.
func AppendBundle(path string, add []BundleStep) (int, error) {
	var existing []BundleStep
	if _, err := os.Stat(path); err == nil {
		var err error
		if existing, err = readBundle(path); err != nil {
			return 0, err
		}
	}
	all := append(existing, add...)
	if err := WriteBundle(path, all); err != nil {
		return 0, err
	}
	return len(all), nil
}

// LoadBundle reads a bundle as playable steps. The bytes become strings
// untouched; any text decoding for display happens in the renderer, the
// same as for capture files read from disk.
func LoadBundle(p string) ([]Step, error) {
	raw, err := readBundle(p)
	if err != nil {
		return nil, err
	}
	steps := make([]Step, len(raw))
	for i, s := range raw {
		steps[i] = Step{
			Name: s.Name, Request: string(s.Request), Response: string(s.Response),
			DelayMs: s.DelayMs,
			NR:      s.NR, NS: s.NS, ScrollR: s.ScrollR, ScrollS: s.ScrollS,
		}
	}
	return steps, nil
}
