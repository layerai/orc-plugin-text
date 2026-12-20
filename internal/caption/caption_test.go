package caption

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font/sfnt"
)

// canvas is a plain dark image, so drawn text stands out.
func canvas(t *testing.T, w, h int) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:], []byte{20, 40, 80, 255})
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func decode(t *testing.T, data []byte) *image.NRGBA {
	t.Helper()

	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewNRGBA(img.Bounds())
	draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)

	return out
}

// ink is the bounding box of pixels close to the color.
func ink(img *image.NRGBA, c color.NRGBA) image.Rectangle {
	var box image.Rectangle
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			p := img.NRGBAAt(x, y)
			if near(p.R, c.R) && near(p.G, c.G) && near(p.B, c.B) {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}

	return box
}

func near(a, b uint8) bool {
	return a > b-8 && a < b+8 || a == b
}

func jpFont(t *testing.T) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "NotoSansJP-Bold-subset.otf"))
	if err != nil {
		t.Fatal(err)
	}

	return data
}

var white = color.NRGBA{255, 255, 255, 255}

func TestRenderSetsTheTextWhereAsked(t *testing.T) {
	for _, position := range []string{"top", "center", "bottom"} {
		opts := Defaults
		opts.Position = position

		out, err := Render(canvas(t, 400, 800), "Bau deine Himmelsinsel", nil, opts)
		if err != nil {
			t.Fatal(err)
		}
		img := decode(t, out)
		if img.Rect != image.Rect(0, 0, 400, 800) {
			t.Fatalf("%s: output is %v, want the input's 400x800", position, img.Rect)
		}

		box := ink(img, white)
		if box.Empty() {
			t.Fatalf("%s: no text was drawn", position)
		}
		mid := (box.Min.Y + box.Max.Y) / 2
		third := map[string]int{"top": 0, "center": 1, "bottom": 2}[position]
		if mid/(800/3) != third {
			t.Errorf("%s: the text is centered at y=%d, outside the %s third", position, mid, position)
		}
		if center := (box.Min.X + box.Max.X) / 2; center < 190 || center > 210 {
			t.Errorf("%s: the text is centered at x=%d, want about 200", position, center)
		}
	}
}

func TestLongTextWrapsWithinTheWidth(t *testing.T) {
	opts := Defaults
	opts.Size = 0.06
	opts.Width = 0.6
	opts.MaxLines = 10
	text := "Join your friends and explore the floating islands together every single day"

	out, err := Render(canvas(t, 400, 800), text, nil, opts)
	if err != nil {
		t.Fatal(err)
	}

	box := ink(decode(t, out), white)
	if box.Dx() > 240 {
		t.Errorf("the text is %dpx wide, over 60%% of 400", box.Dx())
	}
	if box.Dy() < 4*int(0.06*800) {
		t.Errorf("the text is %dpx tall: it did not wrap onto several lines at full size", box.Dy())
	}

	// Held to two lines, it is set smaller instead.
	opts.MaxLines = 2
	out, err = Render(canvas(t, 400, 800), text, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if small := ink(decode(t, out), white); small.Dy() > 116 || small.Dx() > 240 {
		t.Errorf("held to two lines, the text is %v", small)
	}
}

func TestAWordTooWideIsSetSmaller(t *testing.T) {
	opts := Defaults
	opts.Size = 0.1

	out, err := Render(canvas(t, 400, 800), "Himmelsinselbaumeisterschaft", nil, opts)
	if err != nil {
		t.Fatal(err)
	}

	if box := ink(decode(t, out), white); box.Dx() > int(0.86*400) || box.Min.X < 0 {
		t.Errorf("the word is %dpx wide; it should shrink to fit 86%% of 400", box.Dx())
	}
}

func TestJapaneseNeedsAFontWithItsGlyphs(t *testing.T) {
	_, err := Render(canvas(t, 400, 800), "空の島をつくろう", nil, Defaults)
	if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), `no font has a glyph for '空'`) {
		t.Fatalf("with only the bundled font: err = %v", err)
	}

	out, err := Render(canvas(t, 400, 800), "空の島をつくろう", [][]byte{jpFont(t)}, Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if ink(decode(t, out), white).Empty() {
		t.Error("no text was drawn")
	}
}

func TestFontsFallBackPerCharacter(t *testing.T) {
	// The Japanese subset has no Latin letters: they come from the bundled
	// font, the Japanese from the given one.
	out, err := Render(canvas(t, 400, 800), "Skyforge 空の島をつくろう", [][]byte{jpFont(t)}, Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if ink(decode(t, out), white).Empty() {
		t.Error("no text was drawn")
	}
}

func TestJapaneseBreaksBetweenCharactersButNotBeforeClosingMarks(t *testing.T) {
	s := &shaper{faces: mustParse(t, jpFont(t), defaultFont), ppem: 32 * 64}

	words, err := s.words("つくろう。")
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 4 || len(words[3].glyphs) != 2 {
		t.Errorf("got %d words, the last of %d glyphs; want 4, with 。 kept on う", len(words), len(words[len(words)-1].glyphs))
	}
}

func TestWrappedLinesAreBalanced(t *testing.T) {
	s := &shaper{faces: mustParse(t, jpFont(t), defaultFont), ppem: 40 * 64}

	// Eight characters that fit six to a line wrap four and four, not six
	// and two.
	text := "空の島をつくろう"
	greedy, _, err := s.wrap(text, s.ppem*6+s.ppem/2)
	if err != nil {
		t.Fatal(err)
	}
	balanced := balance(s, text, greedy, int((s.ppem*6+s.ppem/2)/64))
	if len(balanced) != 2 || len(balanced[0].glyphs) != 4 || len(balanced[1].glyphs) != 4 {
		var counts []int
		for _, l := range balanced {
			counts = append(counts, len(l.glyphs))
		}
		t.Errorf("balanced lines hold %v glyphs, want [4 4]", counts)
	}
}

func mustParse(t *testing.T, files ...[]byte) []*sfnt.Font {
	t.Helper()

	faces, err := parseFonts(files)
	if err != nil {
		t.Fatal(err)
	}

	return faces
}

func TestStrokeAndBackground(t *testing.T) {
	opts := Defaults
	opts.Stroke = color.NRGBA{0, 0, 0, 255}
	opts.Background = color.NRGBA{242, 179, 61, 255}

	out, err := Render(canvas(t, 400, 800), "Bau deine Himmelsinsel", nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, out)

	band := ink(img, color.NRGBA{242, 179, 61, 255})
	if band.Dx() != 400 || band.Min.Y > int(0.06*800) {
		t.Errorf("the band is %v; want the full width, from near the top", band)
	}
	if text := ink(img, white); !text.In(band) {
		t.Errorf("the text %v is outside the band %v", text, band)
	}
	if ink(img, color.NRGBA{0, 0, 0, 255}).Empty() {
		t.Error("no outline was drawn")
	}
}

func TestRenderRefusesBadInput(t *testing.T) {
	for name, run := range map[string]func() error{
		"no text": func() error {
			_, err := Render(canvas(t, 10, 10), "  ", nil, Defaults)
			return err
		},
		"not an image": func() error {
			_, err := Render([]byte("nope"), "hi", nil, Defaults)
			return err
		},
		"not a font": func() error {
			_, err := Render(canvas(t, 10, 10), "hi", [][]byte{[]byte("OTTOnope")}, Defaults)
			return err
		},
	} {
		if err := run(); !errors.Is(err, ErrInput) {
			t.Errorf("%s: err = %v, want an input error", name, err)
		}
	}
}

func TestParseOptions(t *testing.T) {
	got, err := ParseOptions(map[string]any{"position": "bottom", "size": 0.05, "color": "#2B4F7A", "background": "#FDF6E9CC", "max_lines": 2.0})
	if err != nil {
		t.Fatal(err)
	}
	if got.Position != "bottom" || got.Size != 0.05 || got.MaxLines != 2 ||
		got.Color != (color.NRGBA{0x2B, 0x4F, 0x7A, 0xFF}) || got.Background != (color.NRGBA{0xFD, 0xF6, 0xE9, 0xCC}) {
		t.Errorf("options = %+v", got)
	}

	for params, want := range map[string]map[string]any{
		"use one of top, center, bottom": {"position": "middle"},
		"use a number from 0 to 1":       {"size": 2.0},
		"use a hex color":                {"color": "red"},
		"unknown parameter font_size":    {"font_size": 12.0},
	} {
		if _, err := ParseOptions(want); err == nil || !strings.Contains(err.Error(), params) {
			t.Errorf("%v: err = %v, want %q", want, err, params)
		}
	}
}

func TestIsFont(t *testing.T) {
	if !IsFont(defaultFont) || !IsFont(jpFont(t)) || IsFont(canvas(t, 2, 2)) || IsFont(nil) {
		t.Error("IsFont misjudged a file")
	}
}

func TestMayRead(t *testing.T) {
	for _, c := range []struct {
		mediaType string
		wantImage bool
		read      bool
	}{
		{"image/png", true, true},
		{"image/png", false, false},
		{"video/mp4", true, false},
		{"font/otf", false, true},
		// What Linux's mime.types calls .otf.
		{"application/vnd.oasis.opendocument.formula-template", false, true},
		{"", false, true},
	} {
		if got := MayRead(c.mediaType, c.wantImage); got != c.read {
			t.Errorf("MayRead(%q, %v) = %v, want %v", c.mediaType, c.wantImage, got, c.read)
		}
	}
}
