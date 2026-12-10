package video

import (
	"bytes"
	"fmt"
	"image"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Encoder consumes frames one tick at a time. Generate reuses its frame
// buffer, so an Encoder must copy anything it keeps past the call.
type Encoder interface {
	AddFrame(img image.Image) error
	Close() error
}

// --- GIF: dependency-free, plays anywhere a report is read. --------------

// GIFEncoder writes an animated GIF. Consecutive identical ticks fold into
// the previous frame's delay, and each stored frame is cropped to the
// pixels that actually changed — a moving cursor then costs a few hundred
// bytes per tick instead of a full frame.
type GIFEncoder struct {
	out    io.Writer
	fps    int
	w, h   int
	prev   *image.NRGBA
	frames []*image.Paletted
	delays []int // hundredths of a second, GIF's unit
	rem    float64
	closed bool
}

func NewGIFEncoder(w io.Writer, fps int) *GIFEncoder {
	return &GIFEncoder{out: w, fps: fps}
}

// tickDelay is one frame tick in GIF hundredths, carrying the fraction so
// 15fps (6.66) does not drift slow over a long clip.
func (e *GIFEncoder) tickDelay() int {
	e.rem += 100.0 / float64(e.fps)
	d := int(e.rem)
	e.rem -= float64(d)
	return max(d, 2)
}

func (e *GIFEncoder) AddFrame(img image.Image) error {
	b := img.Bounds()
	if e.prev == nil {
		e.w, e.h = b.Dx(), b.Dy()
		e.prev = image.NewNRGBA(image.Rect(0, 0, e.w, e.h))
		draw.Draw(e.prev, e.prev.Rect, img, b.Min, draw.Src)
		e.append(image.Rect(0, 0, e.w, e.h))
		e.delays[0] = e.tickDelay()
		return nil
	}
	diff := diffRect(e.prev, img)
	if diff.Empty() {
		e.delays[len(e.delays)-1] += e.tickDelay()
		return nil
	}
	draw.Draw(e.prev, diff, img, diff.Min.Add(b.Min), draw.Src)
	e.append(diff)
	e.delays[len(e.delays)-1] = e.tickDelay()
	return nil
}

func (e *GIFEncoder) append(r image.Rectangle) {
	pal := image.NewPaletted(r, palette.Plan9)
	draw.Draw(pal, r, e.prev, r.Min, draw.Src)
	e.frames = append(e.frames, pal)
	e.delays = append(e.delays, 0)
}

func (e *GIFEncoder) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	if len(e.frames) == 0 {
		return fmt.Errorf("no frames to encode")
	}
	disposal := make([]byte, len(e.frames))
	for i := range disposal {
		disposal[i] = gif.DisposalNone
	}
	return gif.EncodeAll(e.out, &gif.GIF{
		Image:     e.frames,
		Delay:     e.delays,
		Disposal:  disposal,
		LoopCount: 0, // loop for ever: a PoC clip in a report should replay
		Config:    image.Config{Width: e.w, Height: e.h},
	})
}

// diffRect bounds the pixels where img differs from prev (same size).
func diffRect(prev *image.NRGBA, img image.Image) image.Rectangle {
	b := prev.Bounds()
	ib := img.Bounds()
	minX, minY, maxX, maxY := b.Dx(), b.Dy(), -1, -1
	// The animator hands over NRGBA; compare Pix directly on that path.
	if n, ok := img.(*image.NRGBA); ok && n.Stride == prev.Stride {
		w := b.Dx()
		for y := 0; y < b.Dy(); y++ {
			rowA := prev.Pix[y*prev.Stride : y*prev.Stride+w*4]
			rowB := n.Pix[y*n.Stride : y*n.Stride+w*4]
			if bytes.Equal(rowA, rowB) {
				continue
			}
			minY = min(minY, y)
			maxY = y
			for x := 0; x < w; x++ {
				if !bytes.Equal(rowA[x*4:x*4+4], rowB[x*4:x*4+4]) {
					minX = min(minX, x)
					maxX = max(maxX, x)
				}
			}
		}
	} else {
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				r1, g1, b1, _ := prev.At(x, y).RGBA()
				r2, g2, b2, _ := img.At(ib.Min.X+x, ib.Min.Y+y).RGBA()
				if r1 != r2 || g1 != g2 || b1 != b2 {
					minX, maxX = min(minX, x), max(maxX, x)
					minY, maxY = min(minY, y), max(maxY, y)
				}
			}
		}
	}
	if maxX < 0 {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

// --- MP4: pipes raw frames to ffmpeg when the machine has it. ------------

// MP4Encoder streams RGBA frames into ffmpeg (libx264). Go's standard
// library has no MP4 encoder, so MP4 output needs ffmpeg on PATH; GIF
// output never does.
type MP4Encoder struct {
	path   string
	ffmpeg string
	fps    int
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr bytes.Buffer
	buf    *image.NRGBA
}

func NewMP4Encoder(path, ffmpeg string, fps int) *MP4Encoder {
	return &MP4Encoder{path: path, ffmpeg: ffmpeg, fps: fps}
}

// FFmpegAvailable reports the ffmpeg binary MP4 output would use.
func FFmpegAvailable(name string) (string, error) {
	if name == "" {
		name = "ffmpeg"
	}
	return exec.LookPath(name)
}

func (e *MP4Encoder) start(w, h int) error {
	ff, err := FFmpegAvailable(e.ffmpeg)
	if err != nil {
		return fmt.Errorf("MP4 output needs ffmpeg: %w (install ffmpeg, or write a .gif instead)", err)
	}
	e.cmd = exec.Command(ff,
		"-y", "-v", "error",
		"-f", "rawvideo", "-pix_fmt", "rgba",
		"-s", fmt.Sprintf("%dx%d", w, h), "-r", fmt.Sprint(e.fps),
		"-i", "-",
		"-an", "-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2",
		"-crf", "18", "-preset", "medium",
		"-movflags", "+faststart",
		e.path,
	)
	e.cmd.Stderr = &e.stderr
	e.stdin, err = e.cmd.StdinPipe()
	if err != nil {
		return err
	}
	return e.cmd.Start()
}

func (e *MP4Encoder) AddFrame(img image.Image) error {
	b := img.Bounds()
	if e.cmd == nil {
		if err := e.start(b.Dx(), b.Dy()); err != nil {
			return err
		}
		e.buf = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	}
	n, ok := img.(*image.NRGBA)
	if !ok || n.Rect != e.buf.Rect {
		draw.Draw(e.buf, e.buf.Rect, img, b.Min, draw.Src)
		n = e.buf
	}
	if n.Stride == b.Dx()*4 {
		_, err := e.stdin.Write(n.Pix)
		return err
	}
	row := make([]byte, b.Dx()*4)
	for y := 0; y < b.Dy(); y++ {
		copy(row, n.Pix[y*n.Stride:y*n.Stride+b.Dx()*4])
		if _, err := e.stdin.Write(row); err != nil {
			return err
		}
	}
	return nil
}

func (e *MP4Encoder) Close() error {
	if e.cmd == nil {
		return fmt.Errorf("no frames to encode")
	}
	if err := e.stdin.Close(); err != nil {
		return err
	}
	if err := e.cmd.Wait(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(e.stderr.String()))
	}
	return nil
}

// --- PNG sequence: for an editor or a hand-run ffmpeg. -------------------

// FramesEncoder writes frame_0000.png, frame_0001.png, ... into a folder.
type FramesEncoder struct {
	dir string
	n   int
}

func NewFramesEncoder(dir string) *FramesEncoder { return &FramesEncoder{dir: dir} }

func (e *FramesEncoder) AddFrame(img image.Image) error {
	if e.n == 0 {
		if err := os.MkdirAll(e.dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(filepath.Join(e.dir, fmt.Sprintf("frame_%04d.png", e.n)))
	if err != nil {
		return err
	}
	defer f.Close()
	e.n++
	return png.Encode(f, img)
}

func (e *FramesEncoder) Close() error { return nil }
