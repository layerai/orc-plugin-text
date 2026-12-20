// Package caption sets text onto an image with real fonts: the exact copy,
// spelled as written, which image models cannot be trusted to draw. It is
// plain Go with no I/O, so it runs the same inside the plugin and in tests.
package caption

import (
	"bytes"
	_ "embed" // the bundled font
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg" // input decoders
	"image/png"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
	_ "golang.org/x/image/webp" // input decoder
)

//go:embed fonts/NotoSans-Bold.ttf
var defaultFont []byte

// ErrInput marks a problem with the request rather than with the plugin:
// text no font can draw, an image that does not decode, an unknown option.
var ErrInput = errors.New("invalid input")

func inputErrorf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInput, fmt.Sprintf(format, args...))
}

// IsFont reports whether a file is a TrueType or OpenType font or collection.
func IsFont(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	switch string(data[:4]) {
	case "\x00\x01\x00\x00", "OTTO", "true", "ttcf":
		return true
	}

	return false
}

// MayRead reports whether a file of this media type can be the image to draw
// on (when one is still wanted) or a font. Fonts are told by their bytes, as
// their media type varies by machine, so only images, video and audio are
// ruled out unread.
func MayRead(mediaType string, wantImage bool) bool {
	switch {
	case strings.HasPrefix(mediaType, "image/"):
		return wantImage
	case strings.HasPrefix(mediaType, "video/"), strings.HasPrefix(mediaType, "audio/"):
		return false
	}

	return true
}

// Render draws text onto the image and returns the result as a PNG of the
// same size. Fonts are tried in order for each character, then the bundled
// Noto Sans Bold; a character none of them has is an error, never a box.
func Render(imageData []byte, text string, fonts [][]byte, opts Options) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(imageData))
	if err != nil {
		return nil, inputErrorf("the image does not decode: %v", err)
	}

	text = strings.TrimSpace(text)
	if text == "" {
		return nil, inputErrorf("there is no text to set: give the asset text, such as text: copy.caption")
	}

	faces, err := parseFonts(append(fonts, defaultFont))
	if err != nil {
		return nil, err
	}

	bounds := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(dst, dst.Bounds(), src, bounds.Min, draw.Src)

	if err := drawText(dst, text, faces, opts); err != nil {
		return nil, err
	}

	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

func parseFonts(files [][]byte) ([]*sfnt.Font, error) {
	faces := make([]*sfnt.Font, 0, len(files))
	for i, data := range files {
		var (
			f   *sfnt.Font
			err error
		)
		if string(data[:min(4, len(data))]) == "ttcf" {
			var c *sfnt.Collection
			if c, err = sfnt.ParseCollection(data); err == nil {
				f, err = c.Font(0)
			}
		} else {
			f, err = sfnt.Parse(data)
		}
		if err != nil {
			return nil, inputErrorf("font %d of %d does not parse: %v", i+1, len(files)-1, err)
		}
		faces = append(faces, f)
	}

	return faces, nil
}

// glyph is one character placed in a line: its font, glyph and advance.
type glyph struct {
	font    *sfnt.Font
	index   sfnt.GlyphIndex
	advance fixed.Int26_6
	space   bool
}

// shaper looks glyphs up across the fallback fonts at one size.
type shaper struct {
	faces []*sfnt.Font
	ppem  fixed.Int26_6
	buf   sfnt.Buffer
}

func (s *shaper) glyph(r rune) (glyph, error) {
	for _, f := range s.faces {
		index, err := f.GlyphIndex(&s.buf, r)
		if err != nil || index == 0 {
			continue
		}
		advance, err := f.GlyphAdvance(&s.buf, index, s.ppem, font.HintingNone)
		if err != nil {
			return glyph{}, err
		}

		return glyph{font: f, index: index, advance: advance, space: unicode.IsSpace(r)}, nil
	}

	return glyph{}, inputErrorf("no font has a glyph for %q (U+%04X): add a font that has it to the asset's inputs: a material with a .ttf or .otf file in from, or a brand entity's refs", r, r)
}

// word is a run that breaks only at its edges: a word in a spaced script,
// or one character of Chinese, Japanese or Korean.
type word struct {
	glyphs []glyph
	width  fixed.Int26_6
	space  bool // a space before it
}

func (s *shaper) words(paragraph string) ([]word, error) {
	var (
		words []word
		cur   word
		space bool
		// after a Chinese, Japanese or Korean character, a break may come
		// before the next one, unless that one is closing punctuation.
		breakAfter bool
	)
	flush := func() {
		if len(cur.glyphs) > 0 {
			words = append(words, cur)
		}
		cur = word{}
	}

	for _, r := range paragraph {
		if unicode.IsSpace(r) {
			flush()
			space = true
			breakAfter = false
			continue
		}

		g, err := s.glyph(r)
		if err != nil {
			return nil, err
		}

		cjk := unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
		if !isClosing(r) && (breakAfter || cjk) {
			flush()
		}
		breakAfter = cjk || isClosing(r)

		if len(cur.glyphs) == 0 {
			cur.space = space
			space = false
		}
		if n := len(cur.glyphs); n > 0 && cur.glyphs[n-1].font == g.font {
			if kern, err := g.font.Kern(&s.buf, cur.glyphs[n-1].index, g.index, s.ppem, font.HintingNone); err == nil {
				cur.glyphs[n-1].advance += kern
				cur.width += kern
			}
		}
		cur.glyphs = append(cur.glyphs, g)
		cur.width += g.advance
	}
	flush()

	return words, nil
}

// isClosing reports whether a character must not start a line, such as a
// Japanese full stop or closing bracket.
func isClosing(r rune) bool {
	return strings.ContainsRune("、。，．・：；？！ーっゃゅょァィゥェォッャュョ）」』】〕〉》", r)
}

// line is a run of words laid out on one line.
type line struct {
	glyphs []glyph
	width  fixed.Int26_6
}

// wrap breaks paragraphs into lines no wider than max, and reports whether
// a single word was wider than max on its own.
func (s *shaper) wrap(text string, max fixed.Int26_6) ([]line, bool, error) {
	spaceGlyph, err := s.glyph(' ')
	if err != nil {
		return nil, false, err
	}

	var (
		lines    []line
		overflow bool
	)
	for _, paragraph := range strings.Split(text, "\n") {
		words, err := s.words(paragraph)
		if err != nil {
			return nil, false, err
		}

		var cur line
		for _, w := range words {
			add := w.width
			if len(cur.glyphs) > 0 && w.space {
				add += spaceGlyph.advance
			}
			if len(cur.glyphs) > 0 && cur.width+add > max {
				lines = append(lines, cur)
				cur = line{}
				add = w.width
			}
			if len(cur.glyphs) > 0 && w.space {
				cur.glyphs = append(cur.glyphs, spaceGlyph)
			}
			cur.glyphs = append(cur.glyphs, w.glyphs...)
			cur.width += add
			if w.width > max {
				overflow = true
			}
		}
		lines = append(lines, cur)
	}

	return lines, overflow, nil
}

// layout picks the largest size up to the requested one at which every word
// fits the width and the text takes at most MaxLines lines.
func layout(faces []*sfnt.Font, text string, size float64, maxWidth int, maxLines int) (*shaper, []line, error) {
	for {
		s := &shaper{faces: faces, ppem: fixed.Int26_6(size * 64)}
		lines, overflow, err := s.wrap(text, fixed.I(maxWidth))
		if err != nil {
			return nil, nil, err
		}
		if (!overflow && len(lines) <= maxLines) || size <= 8 {
			return s, balance(s, text, lines, maxWidth), nil
		}
		size *= 0.92
	}
}

// balance narrows the width text wraps at as far as it can without taking
// another line, so wrapped lines come out about even instead of leaving one
// word, or one character, alone on the last.
func balance(s *shaper, text string, lines []line, maxWidth int) []line {
	if len(lines) < 2 {
		return lines
	}

	lo, hi := 1, maxWidth
	best := lines
	for lo < hi {
		mid := (lo + hi) / 2
		tried, overflow, err := s.wrap(text, fixed.I(mid))
		if err == nil && !overflow && len(tried) <= len(lines) {
			best, hi = tried, mid
		} else {
			lo = mid + 1
		}
	}

	return best
}

func drawText(dst *image.NRGBA, text string, faces []*sfnt.Font, opts Options) error {
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()

	s, lines, err := layout(faces, text, opts.Size*float64(h), int(opts.Width*float64(w)), opts.MaxLines)
	if err != nil {
		return err
	}

	metrics, err := faces[0].Metrics(&s.buf, s.ppem, font.HintingNone)
	if err != nil {
		return err
	}
	size := float64(s.ppem) / 64
	lineHeight := size * opts.LineHeight
	ascent := float64(metrics.Ascent) / 64
	descent := float64(metrics.Descent) / 64
	blockHeight := lineHeight*float64(len(lines)-1) + ascent + descent

	margin := opts.Margin * float64(h)
	var top float64
	switch opts.Position {
	case "top":
		top = margin
	case "center":
		top = (float64(h) - blockHeight) / 2
	case "bottom":
		top = float64(h) - margin - blockHeight
	}

	if opts.Background != nil {
		pad := size * 0.6
		band := image.Rect(0, int(top-pad), w, int(top+blockHeight+pad+0.5))
		draw.Draw(dst, band, image.NewUniform(opts.Background), image.Point{}, draw.Over)
	}

	r := vector.NewRasterizer(w, h)
	for i, l := range lines {
		width := float64(l.width) / 64
		var x float64
		switch opts.Align {
		case "left":
			x = (float64(w) - opts.Width*float64(w)) / 2
		case "center":
			x = (float64(w) - width) / 2
		case "right":
			x = (float64(w)+opts.Width*float64(w))/2 - width
		}
		baseline := top + ascent + lineHeight*float64(i)

		for _, g := range l.glyphs {
			if !g.space {
				if err := addGlyph(r, s, g, x, baseline); err != nil {
					return err
				}
			}
			x += float64(g.advance) / 64
		}
	}

	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	r.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})

	if opts.Stroke != nil {
		radius := max(1, int(size*opts.StrokeWidth+0.5))
		draw.DrawMask(dst, dst.Bounds(), image.NewUniform(opts.Stroke), image.Point{}, dilate(mask, radius), image.Point{}, draw.Over)
	}
	draw.DrawMask(dst, dst.Bounds(), image.NewUniform(opts.Color), image.Point{}, mask, image.Point{}, draw.Over)

	return nil
}

func addGlyph(r *vector.Rasterizer, s *shaper, g glyph, x, baseline float64) error {
	segments, err := g.font.LoadGlyph(&s.buf, g.index, s.ppem, nil)
	if err != nil {
		return err
	}

	pt := func(p fixed.Point26_6) (float32, float32) {
		return float32(x + float64(p.X)/64), float32(baseline + float64(p.Y)/64)
	}
	for _, seg := range segments {
		switch seg.Op {
		case sfnt.SegmentOpMoveTo:
			r.MoveTo(pt(seg.Args[0]))
		case sfnt.SegmentOpLineTo:
			r.LineTo(pt(seg.Args[0]))
		case sfnt.SegmentOpQuadTo:
			ax, ay := pt(seg.Args[0])
			bx, by := pt(seg.Args[1])
			r.QuadTo(ax, ay, bx, by)
		case sfnt.SegmentOpCubeTo:
			ax, ay := pt(seg.Args[0])
			bx, by := pt(seg.Args[1])
			cx, cy := pt(seg.Args[2])
			r.CubeTo(ax, ay, bx, by, cx, cy)
		}
	}
	r.ClosePath()

	return nil
}

// dilate grows a mask by a disk of the radius: the outline drawn under the
// text. It works only inside the text's bounding box.
func dilate(mask *image.Alpha, radius int) *image.Alpha {
	out := image.NewAlpha(mask.Rect)

	box := image.Rectangle{}
	for y := mask.Rect.Min.Y; y < mask.Rect.Max.Y; y++ {
		row := mask.Pix[(y-mask.Rect.Min.Y)*mask.Stride:]
		for x := 0; x < mask.Rect.Dx(); x++ {
			if row[x] != 0 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if box.Empty() {
		return out
	}
	box = box.Inset(-radius).Intersect(mask.Rect)

	var disk []image.Point
	for dy := -radius; dy <= radius; dy++ {
		for dx := -radius; dx <= radius; dx++ {
			if dx*dx+dy*dy <= radius*radius {
				disk = append(disk, image.Pt(dx, dy))
			}
		}
	}

	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			var best uint8
			for _, d := range disk {
				px, py := x+d.X, y+d.Y
				if !(image.Point{px, py}.In(mask.Rect)) {
					continue
				}
				if a := mask.Pix[(py-mask.Rect.Min.Y)*mask.Stride+(px-mask.Rect.Min.X)]; a > best {
					best = a
					if best == 255 {
						break
					}
				}
			}
			out.Pix[(y-out.Rect.Min.Y)*out.Stride+(x-out.Rect.Min.X)] = best
		}
	}

	return out
}

// ---- Options ----

// Options are the recipe's parameters, resolved to their defaults.
type Options struct {
	// Position is where the text block sits: top, center or bottom.
	Position string
	// Align is how lines line up: center, left or right.
	Align string
	// Size is the text's size as a fraction of the image's height.
	Size float64
	// Width is the widest a line gets, as a fraction of the image's width.
	Width float64
	// Margin is the distance from the top or bottom edge, as a fraction of
	// the image's height.
	Margin float64
	// LineHeight is the distance between baselines, in multiples of Size.
	LineHeight float64
	// MaxLines is the most lines the text takes before it is set smaller.
	MaxLines int

	Color       color.Color
	Stroke      color.Color // nil for none
	StrokeWidth float64     // the outline's width, in multiples of Size
	Background  color.Color // a full-width band behind the text; nil for none
}

// Defaults are the options of a request that sets none.
var Defaults = Options{
	Position: "top", Align: "center",
	Size: 0.045, Width: 0.86, Margin: 0.06, LineHeight: 1.2, MaxLines: 3,
	Color: color.NRGBA{255, 255, 255, 255}, StrokeWidth: 0.08,
}

// ParseOptions reads the recipe's parameters over the defaults. Unknown
// parameters are an error, so a typo does not go unnoticed.
func ParseOptions(params map[string]any) (Options, error) {
	o := Defaults

	for key, value := range params {
		var err error
		switch key {
		case "position":
			o.Position, err = oneOf(key, value, "top", "center", "bottom")
		case "align":
			o.Align, err = oneOf(key, value, "center", "left", "right")
		case "size":
			o.Size, err = fraction(key, value)
		case "width":
			o.Width, err = fraction(key, value)
		case "margin":
			o.Margin, err = fraction(key, value)
		case "line_height":
			o.LineHeight, err = number(key, value, 0.5, 4)
		case "max_lines":
			var n float64
			n, err = number(key, value, 1, 20)
			o.MaxLines = int(n)
		case "color":
			o.Color, err = hexColor(key, value)
		case "stroke":
			o.Stroke, err = hexColor(key, value)
		case "stroke_width":
			o.StrokeWidth, err = number(key, value, 0.01, 0.5)
		case "background":
			o.Background, err = hexColor(key, value)
		default:
			err = inputErrorf("unknown parameter %s; image.text takes position, align, size, width, margin, line_height, max_lines, color, stroke, stroke_width and background", key)
		}
		if err != nil {
			return Options{}, err
		}
	}

	return o, nil
}

func oneOf(key string, value any, allowed ...string) (string, error) {
	s, ok := value.(string)
	for _, a := range allowed {
		if ok && s == a {
			return s, nil
		}
	}

	return "", inputErrorf("%s is %v; use one of %s", key, value, strings.Join(allowed, ", "))
}

func number(key string, value any, lo, hi float64) (float64, error) {
	var n float64
	switch v := value.(type) {
	case float64:
		n = v
	case int:
		n = float64(v)
	default:
		return 0, inputErrorf("%s is %v; use a number", key, value)
	}
	if n < lo || n > hi {
		return 0, inputErrorf("%s is %v; use a number from %v to %v", key, value, lo, hi)
	}

	return n, nil
}

func fraction(key string, value any) (float64, error) {
	n, err := number(key, value, 0, 1)
	if err == nil && n == 0 {
		err = inputErrorf("%s is 0; use a fraction of the image above 0", key)
	}

	return n, err
}

// hexColor reads #RGB, #RRGGBB or #RRGGBBAA.
func hexColor(key string, value any) (color.Color, error) {
	s, _ := value.(string)
	hex := strings.TrimPrefix(s, "#")
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	if len(hex) == 6 {
		hex += "ff"
	}

	var c color.NRGBA
	if len(hex) != 8 || !strings.HasPrefix(s, "#") {
		return nil, inputErrorf("%s is %v; use a hex color such as #FDF6E9, or #RRGGBBAA with opacity", key, value)
	}
	if _, err := fmt.Sscanf(hex, "%02x%02x%02x%02x", &c.R, &c.G, &c.B, &c.A); err != nil {
		return nil, inputErrorf("%s is %v; use a hex color such as #FDF6E9, or #RRGGBBAA with opacity", key, value)
	}

	return c, nil
}
