# pocing

[![CI](https://github.com/anhtv-uwu/pocing/actions/workflows/ci.yml/badge.svg)](https://github.com/anhtv-uwu/pocing/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/anhtv-uwu/pocing)](https://github.com/anhtv-uwu/pocing/releases/latest)
[![License](https://img.shields.io/github/license/anhtv-uwu/pocing)](LICENSE)

A CLI tool that generates publication-ready code and HTTP evidence for security reports: editor screenshots, Burp Suite–style request/response images, and Repeater-style screen recordings of whole exploit chains — from the terminal, with no browser, Electron, or GUI dependency. Single self-contained binary with embedded fonts.

---

## Installation

**Prebuilt binaries** — download the archive for your platform from the [latest release](https://github.com/anhtv-uwu/pocing/releases/latest), extract it, and put `pocing` on your `PATH`. `checksums.txt` in the same release verifies the download.

**With Go:**

```bash
go install github.com/anhtv-uwu/pocing@latest
```

**From source** (Go 1.22+):

```bash
git clone https://github.com/anhtv-uwu/pocing
cd pocing
go build -o pocing .
```

MP4 video output additionally needs `ffmpeg` on `PATH`; everything else, GIF included, works with the single binary alone.

---

## Quick start

```bash
# Burp-style still of one exchange, with the finding boxed in both panels
pocing http -r assets/request.http -s assets/response.http --hr 7 --hs 7 -o evidence.png

# The bundled five-step sample chain, recorded as a Repeater video
pocing video --bundle assets/example.poc.zip --seed 42 -o poc.gif

# Capture a live exchange now, replay it as a video later
pocing curl -o chain.poc.zip --new -- https://api.example.com/me -H 'Authorization: Bearer …'
pocing video --bundle chain.poc.zip -o poc.gif
```

Every command prints what it wrote and exits non-zero on failure; `pocing <command> --help` lists all flags.

---

## Features

- **VS Code Dark+ aesthetics** — window chrome with rounded corners, tab bar, gutter, syntax highlighting
- **Brand-colored file icons** — 260+ extensions and filenames (`Dockerfile`, `go.mod`, `.env`, `pom.xml`), each a real Nerd Fonts logo in its language color
- **10 built-in themes** — VS Code Dark+, Dracula, Nord, Catppuccin Mocha, GitHub Dark, Gruvbox, One Dark, Monokai, Solarized Dark, Rosé Pine
- **Line selection** — render only the lines you need (`1,5,10-20,30-40`), with gap bands stating how many lines were skipped
- **Context mode** — automatically include N lines around highlighted lines (`--context 5`)
- **Point at the finding, not the line** — mark a column range (`-H "7:63-85"`) or, better, paste the value itself (`-m "sk_live_4xT9mK2pQrN8vW1"`) and let `pocing` locate every occurrence
- **Code captions** — `-L` adds a strip stating what the code image proves, drawn outside the window so it never reads as something the tool under test printed
- **Word wrap** — wrap long lines with continuation indicators; wraps automatically rather than cropping
- **HTTP evidence mode** — side-by-side Request / Response pane that mimics Burp Suite's message editor, so evidence reads like a Burp screenshot
- **Repeater video mode** — a chain of captures becomes a screen-recording-style clip: the cursor clicks each Repeater tab, scrolls long messages, clicks Send, waits out a drawn network delay, and the response lands (Burp light theme)
- **`pocing curl`** — performs a curl command and appends the raw exchange, binary-safe and timed, to a compressed `.poc.zip` bundle that `pocing video --bundle` plays back; encoded response bodies are stored decoded, the way Burp's message editor shows them
- **Stdin support** — pipe code directly without creating a temp file
- **Self-contained binary** — JetBrains Mono, DejaVu Sans Mono, Inter and Symbols Nerd Font are embedded; no runtime dependencies

---

## Usage

### Code evidence

```
pocing [file] [flags]
```

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--lang` | `-l` | auto | Language for syntax highlighting |
| `--lines` | `-n` | all | Lines to include, e.g. `1,5,10-20` |
| `--highlight` | `-H` | — | Regions to highlight in red: `15`, `13,15`, `10-20`, or `15:20-45` for columns |
| `--mark` | `-m` | — | Highlight every occurrence of this text. Repeatable |
| `--label` | `-L` | — | Caption stating what the image proves |
| `--context` | `-c` | 0 | Include N context lines around each highlighted line |
| `--wrap` | `-w` | false | Wrap long lines at a column boundary |
| `--wrap-width` | | 100 | Column width when wrapping (implies `--wrap`; floor 20) |
| `--title` | `-t` | file path | Title shown in the tab bar |
| `--theme` | `-T` | `vscode-dark` | Color theme |
| `--output` | `-o` | `output.png` | Output PNG path |
| `--list-themes` | | | Print available themes and exit |

#### Examples

```bash
# Render a full file
pocing auth.go -o evidence.png

# Highlight a specific vulnerability (line 42)
pocing auth.py -H 42 -o evidence.png

# Box the secret itself — no column counting
pocing auth.py -m "sk_live_4xT9mK2pQrN8vW1" -o evidence.png

# Or give the columns explicitly
pocing auth.py -H "42:18-41" -o evidence.png

# Caption it so the image explains itself in the report
pocing auth.py -m "sk_live_4xT9mK2pQrN8vW1" \
  -L "SOLTAU-005 · client secret hardcoded in the mobile build" -o evidence.png

# Highlight with 5 lines of context — ideal for SAST findings
pocing auth.py -H 42 -c 5 -o evidence.png

# Non-contiguous lines with gap indicator
pocing config.go -n "1-10,45-60" -H "52,57" -o evidence.png

# Wrap long lines (e.g. YAML with inline comments)
pocing application.yml -H "13,15" -c 4 -w -o evidence.png

# From stdin
cat vuln.js | pocing -l javascript -t "vuln.js" -H 8 -o evidence.png

# Dracula theme
pocing secrets.py -H 15 -T dracula -o evidence.png
```

**Highlight + context (VS Code Dark+):**

```bash
pocing render/render.go -m "maxImageHeight" -c 4 -o evidence.png
```

![Highlight with context](assets/example-highlight-context.png)

**Dracula theme, two marks found by content:**

```bash
pocing main.go -m "io.ReadAll" -m "filepath.IsAbs" -c 3 -T dracula -o evidence.png
```

![Dracula theme](assets/example-dracula.png)

**Catppuccin Mocha, line selection plus a content mark:**

```bash
pocing render/theme.go -n "1-32" -m "ChromeBg" -T catppuccin-mocha -o evidence.png
```

![Catppuccin Mocha](assets/example-catppuccin.png)

### HTTP evidence

```
pocing http -r <request-file> -s <response-file> [flags]
```

Renders a side-by-side Request / Response pane built to look like Burp Suite's message editor: title strip, `Pretty | Raw | Hex` view tabs with the active one underlined, dense line spacing, a gutter with no rule, and wrapped rows left unnumbered the way Burp does it.

HTTP images contain only the Burp-style panels, with no caption strip underneath.

The default is Burp's **light** theme, fitted pixel-by-pixel against real Burp Suite captures: regular-weight DejaVu Sans Mono message text (`--bold` for the heavier cut), header names in navy with near-black values, cookie / query / form parameter names in blue and values in dark red, HTML tags in magenta with blue attributes, Inter Bold titles and Inter chrome, the orange `Pretty` underline, the eye-slash / blue wrap pill / `\n` / menu controls, the layout switch on the Response panel, a grey current-line band, the bottom search toolbar (`?`, gear, previous / next, *Search* field) and the scroll lane. HTML bodies are re-indented the way Burp's Pretty view shows them (`--raw-html` keeps them as sent). Rows word-wrap after a space, or after the `"` that opens an attribute value, with a hanging indent. Long panels are capped at 32 visible rows (`--max-lines`) with a scrollbar thumb positioned on the highlighted rows. `--theme dark` is Burp's macOS **dark** theme: the same layout, chrome and text rendering with every colour measured from a real dark-mode capture (pale-blue start line and header names, grey values, gold HTML tags, periwinkle attributes, green values, the blue wrap pill and layout switch, the `#2f3133` current-line band).

Message text is DejaVu Sans Mono (Menlo's freely licensed Bitstream Vera ancestor; Menlo itself is not shipped) at Burp's 13px, unhinted, forced onto Burp's 8px cells and with its baseline, x-height, cap and ascender snapped to whole pixels so it reads as compactly as Burp on macOS.

**Vietnamese and other accented text.** DejaVu Sans Mono covers only part of Latin Extended Additional, so 46 Vietnamese letters (`ả ấ ầ ẩ ẫ ắ ẳ ẵ ẻ ế ề ể ễ ỉ ỏ ố ồ ổ ỗ ở ủ ử ỷ` and their capitals) have no glyph in it and used to come out as `.notdef` boxes. They are now assembled from that same font — a precomposed base plus one combining mark, raised over a tall base the way the font's own stacked accents are — rather than borrowed from a second typeface, so a Vietnamese word keeps one design throughout and every character still occupies exactly one Burp cell. Input is decoded as UTF-8 with any BOM stripped, invalid bytes replaced, and text normalised to NFC, so a capture saved in decomposed form does not print its tone marks in their own columns.

| Flag | Description |
|------|-------------|
| `-r` | File containing the raw HTTP request |
| `-s` | File containing the raw HTTP response |
| `--hr` | Regions to highlight in the request: `8-9`, or `8:20-45` for columns |
| `--hs` | Regions to highlight in the response: `4`, or `4:12-60` for columns |
| `--mark` / `-m` | Highlight every occurrence of this text in either panel. Repeatable |
| `--nr` | Lines to include from the request, e.g. `1-20` |
| `--ns` | Lines to include from the response, e.g. `1-30` |
| `-c` | Include N context lines around each highlighted line |
| `--wrap-width` | Columns per panel (default: 71) |
| `--theme` | `light` (default) or `dark` (`burp-light` / `burp-dark` / `burp` are accepted aliases) |
| `--bold` | Bold message text (Burp itself draws regular) |
| `--raw-html` | Show HTML bodies as sent instead of Burp's re-indented Pretty view |
| `--max-lines` | Visible rows per panel, default 32; longer panels get a scrollbar and the view centres on highlights (`0` = show everything) |
| `--caret-r` / `--caret-s` | Line carrying the grey current-line band in the request / response (default 1; `0` = none) |
| `--scroll-r` / `--scroll-s` | Line the request / response view starts at, like a scrolled editor (default: top, or centred on highlights) |
| `-o` | Output PNG path |

There is no `-T` here. HTTP evidence always renders in a Burp palette, light or dark: a reader recognises a proxy capture at a glance, and a Dracula-tinted pane labelled *Request / Response / Pretty / Raw / Hex* is a screenshot of an application that does not exist.

`-c` only applies to a panel that has highlights, so a response-only finding still renders its request in full.

#### Examples

```bash
# Basic HTTP evidence
pocing http -r request.http -s response.http -o evidence.png

# Highlight the credential leak line in request and the token in response
pocing http -r request.http -s response.http --hr "7" --hs "7" -o evidence.png

# Wider panels for responses with long headers
pocing http -r req.http -s res.http --wrap-width 110 -o evidence.png

# A long body: a 32-row Burp viewport scrolled to the finding
pocing http -r req.http -s res.http --hs 1520 -o evidence.png

# ...or show every line (tall image), or 6 lines of context only
pocing http -r req.http -s res.http --max-lines 0 -o evidence.png
pocing http -r req.http -s res.http --hs 1520 -c 6 -o evidence.png

# Burp's dark theme
pocing http -r req.http -s res.http --theme dark -o evidence.png

# Response headers only
pocing http -r req.http -s res.http --ns 1-30 -o evidence.png

# Box a value wherever it appears, in either panel
pocing http -r req.http -s res.http \
  -m "sk_live_4xT9mK2pQrN8vW1" -m "read:users write:admin" \
  -o evidence.png
```

**Credential leak — highlighted request line 7, response line 7:**

```bash
pocing http -r request.http -s response.http --hr 7 --hs 7 -o evidence.png
```

![HTTP evidence](assets/example-http.png)

**Request file format** (`request.http`):
```
POST /oauth2/token HTTP/2
Host: auth.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=client_credentials&client_secret=EXPOSED_SECRET
```

**Response file format** (`response.http`):
```
HTTP/2 200 OK
Content-Type: application/json

{"access_token": "eyJ..."}
```

### Repeater video

```
pocing video (--manifest seq.json | --dir captures/ | --pair req.http,res.http) [flags]
```

A finding is often a chain — leak a secret, trade it for a token, call the admin endpoint — and a chain argues better as a recording than as three stills. `pocing video` plays the captures in Burp Repeater (light theme: grey numbered tabs with the active one's orange underline, orange Send, the gear button, Cancel, the history groups, Burp AI — geometry measured from retina captures, colours resolved from the theme Burp itself ships, `burp/theme/LightTheme.json` over `BurpLaf.properties`). The message editors gain the same extra tabs Burp adds: a GraphQL tab when a GraphQL request is detected, a JSON Web Token tab when the request bears a JWT, and Render wakes for images as well as markup. The cursor moves the way a hand does — one fast stroke that lands a few pixels off the tab or the Send button, a beat, a short correction onto it, at Fitts's-law speed, each tab worked at its own pace — hovers, clicks, and reads the request; clicks Send; then waits while the request is in flight, with Send greyed disabled and Cancel live and no spinner, because Burp shows none, for a network delay drawn per step (skewed like real waits, `--min-delay` / `--max-delay` bound it, a step may pin its own with `delay_ms`). The response then replaces the empty pane in one go, the history-back button wakes, and the cursor works down the response in short reading hops, never quite pixel-still. Nothing here timing-wise is fixed: hover, press, reading and waiting all vary per run, and the `--seed` the run prints replays the same performance exactly.

Give the chain one of three ways:

```bash
# A folder of pairs, played in name order
pocing video --dir assets/video -o poc.gif
#   assets/video/01-request.http + 01-response.http, 02-…, 03-…

# A manifest, when steps need names, pinned delays or line ranges
pocing video --manifest assets/video/manifest.json -o poc.gif

# Pairs spelled out, repeatable, in tab order
pocing video --pair req1.http,res1.http --pair req2.http,res2.http -o poc.gif
```

The manifest is JSON; paths resolve beside it, and every field but the two files is optional:

```json
{ "steps": [
  { "name": "1", "request": "01-request.http", "response": "01-response.http",
    "delay_ms": 900, "ns": "1-48", "scroll_s": 14 }
] }
```

Output is chosen by extension. A `.gif` needs nothing else installed — still ticks fold into one frame and changed regions are cropped, so a 20-second clip is a megabyte or two at the default scale. An `.mp4` pipes frames to `ffmpeg` (libx264), and fails loudly when ffmpeg is absent rather than writing something else under that name. `--format frames` writes a PNG sequence for an editor or a hand-run ffmpeg.

Long messages are read by scrolling, the way a person reads them: before Send the cursor wheels down the request (to the end, partway into a very long one — and sometimes, for a very long one, not at all), pauses, and wheels back up; after the response lands it does the same there. `--no-scroll` turns that off. Each step may also choose what the editor shows and where it opens, in the manifest or bundle (`"nr"`, `"ns"`, `"scroll_r"`, `"scroll_s"`) or for every step at once (`--nr` / `--ns`). A recording draws no highlight or mark overlays, because a real Burp screen shows none; `--hr` / `--hs` / `--mark` stay where they belong, on the stills from `pocing http`.

| Flag | Description |
|------|-------------|
| `--manifest` / `--dir` / `--pair` / `--bundle` | The chain, exactly one of the four |
| `--nr` / `--ns` | Request / response lines to show on every step, e.g. `1-20,30` (a step's own `nr`/`ns` wins) |
| `--no-scroll` | Never scroll long messages; the view stays at each step's `scroll_r`/`scroll_s` |
| `-o` | Output `.gif` or `.mp4` (default: `poc.gif`), or a folder with `--format frames` |
| `--fps` | Frames per second (default 30) |
| `--seed` | Seed for cursor paths and every drawn timing (0 draws one and prints it) |
| `--min-delay` / `--max-delay` | Network wait bounds, ms (default 450 / 2000) |
| `--speed` | Playback speed; 2 plays everything twice as fast |
| `--scale` | Output size against the 2× render (default 0.75; 0.5 is Burp at 1×, 1 is full retina and the sharpest) |
| `--wrap-width`, `--max-lines`, `--bold`, `--raw-html` | As in `pocing http` |
| `--click-ripple` | Stamp an expanding ring on each click (off by default: a real recording has none) |
| `--ffmpeg` | ffmpeg binary for MP4 output |

**The sample chain in `assets/video/`** — leaked secret to token to a 159-line admin user list to a GraphQL query to an HTML dashboard, exercising the whole performance: a request too tall for the view is scrolled before Send, the long response is scrolled through after it lands, the request panel gains its GraphQL and JSON Web Token tabs, and the last step opens mid-response (`scroll_s`) inside a chosen line range (`ns`). The same chain is packed as `assets/example.poc.zip`, the bundle format `pocing curl` writes:

```bash
pocing video --bundle assets/example.poc.zip --seed 42 -o assets/example-video.gif
```

![Repeater video](assets/example-video.gif)

The dark Repeater chrome has not been modelled yet, so video is light-only for now; `--theme dark` in `pocing http` is unaffected.

### Capturing a chain with `pocing curl`

```
pocing curl [-o chain.poc.zip] [--name label] [--new] -- <curl arguments>
pocing curl --from-file copy-as-curl.txt
```

Instead of saving captures by hand, perform them: `pocing curl` runs the command (the flags a tester pastes most: `-X -H -d --json -u -b -A -e -k -L -I -G --compressed --max-time`; an unknown flag is named in an error, never silently dropped) and appends the raw exchange — binary bodies byte for byte, except that a `Content-Encoding` of gzip, deflate or brotli is always decoded before storage, exactly as Burp's message editor presents it, with no flag needed — as the next step of a **bundle**, one compressed `.poc.zip` holding a `manifest.json` and every step's `NN-request.http` / `NN-response.http`. Redirects followed with `-L` become one step per hop, and the time the exchange really took is stored as the step's `delay_ms`, so the video waits as long as your network did. `--from-file` reads a pasted "Copy as cURL" whole, quotes, line continuations and `$'…'` escapes included. Then one command plays the chain:

```bash
pocing curl -o chain.poc.zip --new -- https://api.example.com/login -H 'Content-Type: application/json' --json '{"user":"a","pass":"b"}'
pocing curl -o chain.poc.zip -- https://api.example.com/admin/users -H 'Authorization: Bearer …'
pocing video --bundle chain.poc.zip -o poc.gif
```

The request side is listed the way Burp lists a curl request (Host first, curl's own headers, then yours, under the protocol the server answered in) and the response body is shown de-chunked under its real `Content-Length`, as Burp shows it; response header order is alphabetical, because Go's client does not retain wire order.

**Compatibility notes.** `pocing curl` is a built-in implementation of the curl subset above (clustered short flags and attached values included), not the curl binary — real curl does not need to be installed, but anything outside the subset fails with the flag named rather than being quietly dropped. The notable gaps are multipart uploads (`-F`), client certificates (`--cert`/`--key`/`--cacert`), Digest and NTLM authentication (`-u` is Basic only; pass a finished `Authorization:` header with `-H`), cookie files (`-b` takes the cookie string), and `--proxy` as a flag (the `http_proxy` / `https_proxy` environment variables are honored). Two deliberate differences from real curl: a schemeless host defaults to `https://`, and `--data-urlencode` sends its value raw. The TLS fingerprint is Go's rather than libcurl's, the default `User-Agent` is `curl/8.5.0`, the default timeout is 30 s, and redirects are followed for at most 10 hops. Encodings pocing cannot undo (for example zstd) are stored raw with their header intact.

---

## Themes

```bash
pocing --list-themes
```

| Key | Name |
|-----|------|
| `vscode-dark` *(default)* | VS Code Dark+ |
| `burp-light` | Burp Suite (light) — the `pocing http` default, and **only** there |
| `burp` | Burp Suite (dark) — used by `pocing http --theme burp` and **only** there: its style covers the HTTP lexer's tokens, so source code would render flat |
| `dracula` | Dracula |
| `nord` | Nord |
| `catppuccin-mocha` | Catppuccin Mocha |
| `github-dark` | GitHub Dark |
| `gruvbox` | Gruvbox |
| `one-dark` | One Dark |
| `monokai` | Monokai |
| `solarized-dark` | Solarized Dark |
| `rose-pine` | Rosé Pine |

---

## Behavior

Guards against shipping a screenshot that proves nothing:

- **No matching lines** → error, exit 1. `-n 500-600` on a 100-line file will not emit a blank PNG. Same for `--nr` / `--ns`, and for an empty request or response file.
- **Body too long to look at** → a 3000-line response renders 129 000px tall, past the 32 767px browsers decode. `pocing` refuses before allocating (which would cost about a gigabyte) and names the fix; past 8 000px it warns but still renders, because that call is yours.
- **Nothing highlighted** → warning on stderr. The image is still written, but you are told the `-H` / `--hr` / `--hs` lines are not in the output.
- **`-m` matched nothing** → warning naming the literal. Shipping a screenshot whose marker silently missed is the failure this tool exists to prevent.
- **Content too wide** → wraps automatically at the widest column that fits and says so, instead of cropping the line. Use `--wrap-width` to pick the width yourself.
- **Skipped lines** → the gap band states the count (`··· 37 lines skipped`), so a reader can tell how much was left out.

---

## Integration

### Calling pocing from scripts

`pocing` is built to be called from scripts and CI pipelines: it is fully non-interactive (no dialogs, no GUI), writes progress and errors to stderr, exits 0 on success and 1 on failure, and is deterministic for fixed input — pass the same `--seed` and a video replays byte-identically.

```python
import subprocess

def generate_evidence(file_path: str, highlight_lines: str, context: int = 5, output: str = "evidence.png") -> str:
    result = subprocess.run([
        "pocing", file_path,
        "--highlight", highlight_lines,
        "--context", str(context),
        "--output", output,
    ], capture_output=True, text=True)
    if result.returncode != 0:
        raise RuntimeError(result.stderr)
    return output
```

### SAST pipeline

```yaml
# GitHub Actions example
- name: Generate vulnerability evidence
  run: |
    pocing src/auth/login.py \
      --highlight "${{ env.VULN_LINE }}" \
      --context 5 \
      --theme github-dark \
      --output evidence/${{ env.FINDING_ID }}.png
```

---

## How it works

```
Source file
    │
    ▼
highlight.Tokenize()          ← chroma lexer (200+ languages)
    │  syntax tokens with RGB colors
    ▼
highlight.FilterLines()       ← apply --lines spec, insert gap sentinels
    │
    ▼
render.buildVisualLines()     ← apply word wrap if --wrap
    │
    ▼
render.Render()               ← 4-pass image composition
    │   Pass 1: fill backgrounds (editor, tab bar, gutter)
    │   Pass 2: draw header (tab bar or HTTP panel header)
    │   Pass 3: draw visual lines (line numbers, tokens, highlights)
    │   Pass 4: draw highlight border
    ▼
png.Encode()                  ← output PNG at 144 DPI (2× retina quality)
```

For HTTP mode, `RenderHTTP()` runs two parallel render passes and composites the panels side by side with a vertical divider.

---

## Supported languages

Any language supported by [chroma](https://github.com/alecthomas/chroma) — 200+ lexers including Go, Python, JavaScript, TypeScript, Java, Rust, PHP, Ruby, C/C++, C#, YAML, JSON, SQL, Bash, HCL/Terraform, XML, HTML, and HTTP.

Language is auto-detected from the file extension. Override with `--lang`:

```bash
pocing payload.txt --lang sql -H 3 -o evidence.png
```

---

## File type icons

Icons are rendered using [Symbols Nerd Font](https://www.nerdfonts.com/) embedded in the binary. Supported file types with distinct icons:

`.go` `.py` `.js` `.ts` `.tsx` `.jsx` `.rs` `.java` `.rb` `.php` `.cs` `.c` `.cpp` `.h` `.html` `.css` `.scss` `.yaml` `.yml` `.md` `.sh` `.sql` `.tf` `.hcl` `.xml`

---

## Dependencies

| Package | Purpose |
|---------|---------|
| [alecthomas/chroma](https://github.com/alecthomas/chroma) | Syntax highlighting (200+ languages) |
| [alecthomas/kong](https://github.com/alecthomas/kong) | CLI flag parsing |
| [andybalholm/brotli](https://github.com/andybalholm/brotli) | Brotli decoding for `pocing curl` captures |
| [golang.org/x/image](https://pkg.go.dev/golang.org/x/image) | Font rendering, image primitives |
| [golang.org/x/text](https://pkg.go.dev/golang.org/x/text) | Unicode normalisation (NFC/NFD) for accented text |

**Embedded assets:**
- [JetBrains Mono](https://www.jetbrains.com/lp/mono/) — code font (SIL Open Font License 1.1)
- [DejaVu Sans Mono](https://dejavu-fonts.github.io/) — Burp HTTP message text (Bitstream Vera / DejaVu licence, `font/LICENSE-DejaVu.txt`)
- [Inter](https://rsms.me/inter/) — Burp HTTP chrome and titles (SIL Open Font License 1.1, `font/LICENSE-Inter.txt`)
- [Symbols Nerd Font](https://www.nerdfonts.com/) — file type icons (MIT License)

---

## License

MIT — see [LICENSE](LICENSE).

Third-party licenses:
- **JetBrains Mono**: [SIL Open Font License 1.1](https://scripts.sil.org/OFL)
- **DejaVu Sans Mono**: Bitstream Vera / DejaVu licence (`font/LICENSE-DejaVu.txt`)
- **Inter**: [SIL Open Font License 1.1](https://scripts.sil.org/OFL) (`font/LICENSE-Inter.txt`)
- **Symbols Nerd Font**: [MIT License](https://github.com/ryanoasis/nerd-fonts/blob/master/LICENSE)
- **chroma**: [MIT License](https://github.com/alecthomas/chroma/blob/master/COPYING)
- **kong**: [MIT License](https://github.com/alecthomas/kong/blob/master/LICENSE)
- **brotli** (andybalholm/brotli): [MIT License](https://github.com/andybalholm/brotli)
