// Package e2e runs the plugin inside orc: orc init, orc build and orc plan
// on a project that captions a screen in two locales.
package e2e

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(file))
}

func buildPlugin(t *testing.T, dir string) {
	t.Helper()

	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", filepath.Join(dir, "text.wasm"), ".")
	cmd.Dir = repoRoot()
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the plugin: %v\n%s", err, out)
	}
}

// orc runs the orc this module pins as a tool.
func orc(t *testing.T, args ...string) (string, error) {
	t.Helper()

	cmd := exec.Command("go", append([]string{"tool", "orc"}, args...)...)
	cmd.Dir = repoRoot()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()

	return out.String(), err
}

func write(t *testing.T, root, rel string, content []byte) {
	t.Helper()

	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// screen is a plain 360x780 capture of an app.
func screen(t *testing.T) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, 360, 780))
	for y := range 780 {
		for x := range 360 {
			img.Set(x, y, color.NRGBA{20, 40, 80, 255})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

const assetYAML = `version: orc/v1
kind: Asset
name: shot
recipe: image.text
from: [material.screen, material.font_ja]
text: copy.caption
per: locale
position: bottom
background: "#2B4F7A"
color: "#FDF6E9"
`

// project captions material.screen with copy.caption in English and
// Japanese, the Japanese in a font the project supplies.
func project(t *testing.T) string {
	t.Helper()
	t.Setenv("ORC_CACHE_DIR", filepath.Join(os.TempDir(), "orc-plugin-text-e2e-cache"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	root := t.TempDir()
	buildPlugin(t, filepath.Join(root, "plugins"))

	font, err := os.ReadFile(filepath.Join(repoRoot(), "internal", "caption", "testdata", "NotoSansJP-Bold-subset.otf"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "fonts/NotoSansJP-Bold.otf", font)
	write(t, root, "screens/home.png", screen(t))

	write(t, root, "project.yaml", []byte(`version: orc/v1
kind: Project
name: text-e2e
plugins:
  text: { path: plugins/text.wasm }
routes:
  generate:
    "image.text": text
locales: [en, ja]
`))
	write(t, root, "inputs.yaml", []byte(`version: orc/v1
kind: Material
name: screen
files: screens/home.png
---
version: orc/v1
kind: Material
name: font_ja
files: fonts/NotoSansJP-Bold.otf
---
version: orc/v1
kind: Copy
name: caption
text:
  en: Build your sky island
  ja: 空の島をつくろう
`))
	write(t, root, "assets.yaml", []byte(assetYAML))

	if out, err := orc(t, "init", "--yes", root); err != nil {
		t.Fatalf("orc init: %v\n%s", err, out)
	}

	return root
}

func outputs(t *testing.T, root string) map[string]string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, ".orc", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Nodes map[string]struct {
			Outputs []string `json:"outputs"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}

	out := map[string]string{}
	for node, entry := range st.Nodes {
		if strings.HasPrefix(node, "asset.") && len(entry.Outputs) == 1 {
			out[node] = entry.Outputs[0]
		}
	}

	return out
}

func stored(t *testing.T, root, ref string) image.Image {
	t.Helper()

	hex := strings.TrimPrefix(ref, "sha256:")
	data, err := os.ReadFile(filepath.Join(root, ".orc", "store", "sha256", hex[:2], hex[2:]))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s is not a PNG: %v", ref, err)
	}

	return img
}

func TestCaptionsEachLocale(t *testing.T) {
	root := project(t)

	out, err := orc(t, "build", "-y", root)
	if err != nil {
		t.Fatalf("orc build: %v\n%s", err, out)
	}

	got := outputs(t, root)
	en, ja := got["asset.shot[en]"], got["asset.shot[ja]"]
	if en == "" || ja == "" || en == ja {
		t.Fatalf("outputs = %v; want a different image for each locale", got)
	}

	for _, ref := range []string{en, ja} {
		img := stored(t, root, ref)
		if img.Bounds() != image.Rect(0, 0, 360, 780) {
			t.Errorf("%s is %v, want the screen's 360x780", ref, img.Bounds())
		}

		// The band spans the bottom, behind the text; the top is the
		// screen as it was.
		if r, g, b, _ := img.At(4, 720).RGBA(); r>>8 != 0x2B || g>>8 != 0x4F || b>>8 != 0x7A {
			t.Errorf("%s: no band at the bottom", ref)
		}
		if r, g, b, _ := img.At(180, 100).RGBA(); r>>8 != 20 || g>>8 != 40 || b>>8 != 80 {
			t.Errorf("%s: the top of the screen changed", ref)
		}
	}

	// Built once, it is up to date.
	plan, err := orc(t, "plan", root)
	if err != nil || strings.Contains(plan, "build asset.shot") {
		t.Errorf("orc plan after the build: %v\n%s", err, plan)
	}
}

func TestTextNoFontCanDrawFails(t *testing.T) {
	root := project(t)
	write(t, root, "assets.yaml", []byte(strings.Replace(assetYAML, "from: [material.screen, material.font_ja]", "from: material.screen", 1)))

	out, err := orc(t, "build", "-y", root)
	if err == nil || !strings.Contains(out, "no font has a glyph for '空'") {
		t.Fatalf("building Japanese with only the bundled font: err = %v\n%s", err, out)
	}
}

func TestABrandEntityCarriesTheFont(t *testing.T) {
	root := project(t)
	write(t, root, "brand.yaml", []byte(`version: orc/v1
kind: Entity
name: skyforge
type: brand
refs: [fonts/NotoSansJP-Bold.otf]
`))
	asset := strings.Replace(assetYAML, "from: [material.screen, material.font_ja]", "from: material.screen\nuses: [entity.skyforge]", 1)
	write(t, root, "assets.yaml", []byte(asset))

	out, err := orc(t, "build", "-y", root)
	if err != nil {
		t.Fatalf("orc build: %v\n%s", err, out)
	}
	if got := outputs(t, root); got["asset.shot[ja]"] == "" {
		t.Fatalf("outputs = %v", got)
	}
}
