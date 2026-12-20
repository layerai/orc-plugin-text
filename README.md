# ORC plugin for text

Sets text onto images for [ORC](https://github.com/layerai/orc) with real fonts: captions on app
store screenshots, titles on key art, labels on ad creatives. Image models draw letters from
patterns rather than spelling, so they misspell copy, above all in languages they saw less of
("Bau deine Himmelsinsel" comes out as "Bau diere HimmelsInsol"). Have the model draw the art with
no text, then route `image.text` to this plugin to set the copy exactly as written, in every
locale.

The plugin runs entirely inside orc. It reads the image and fonts from orc's store, draws the text
and stores the result, so it needs no account and no server, makes no network requests, and asks
for no hosts. It needs orc 0.12 or later, which gives plugins `orc_store_read` and `orc_store_put`.

## Setup

Declare the plugin and route `image.text` to it in `project.yaml`, next to the generator that draws
the art:

```yaml
plugins:
  text: { source: layerai/orc-plugin-text, version: "~> 0.1" }
  comfy: { source: layerai/orc-plugin-comfy, version: "~> 0.1" }
routes:
  generate:
    "image.text": text
    "image.*": comfy
```

Then run `orc init` to install it.

## The `image.text` recipe

```yaml
version: orc/v1
kind: Asset
name: shot_build
recipe: image.text
from: [asset.shot_build_art, material.font_ja]   # the image, then any fonts
text: copy.caption_build
per: locale
position: top
size: 0.05
color: "#FDF6E9"
background: "#2B4F7A"
```

- **The image** is the first image among the asset's `from` inputs: an asset's output or a material's
  file. The output is a PNG of the same size.
- **The text** is the asset's `text` copy, in the instance's locale. A newline in the copy starts a
  new line; otherwise lines wrap at spaces, and between any two characters of Chinese, Japanese
  or Korean, never before closing punctuation such as `。`. Wrapped lines are balanced to about even
  widths.
- **Fonts** are `.ttf`, `.otf` or `.ttc` files among the asset's inputs: a material in `from`, or a
  reference file of an entity in `uses`, such as a brand's typeface. For each character the plugin
  takes the first font that has it, in input order, then the bundled Noto Sans Bold, which covers
  Latin, Greek and Cyrillic. A character no font has fails the build with `invalid_input` and names
  the character, instead of drawing a box. Chinese, Japanese and Korean need a font of their own,
  such as [Noto Sans JP](https://github.com/notofonts/noto-cjk).

| Parameter | Default | What it sets |
| --- | --- | --- |
| `position` | `top` | Where the text block sits: `top`, `center` or `bottom` |
| `align` | `center` | How lines line up: `center`, `left` or `right` |
| `size` | `0.045` | The text's size, as a fraction of the image's height |
| `width` | `0.86` | The widest a line gets, as a fraction of the image's width |
| `margin` | `0.06` | The distance from the top or bottom edge, as a fraction of the image's height |
| `line_height` | `1.2` | The distance between lines, in multiples of the size |
| `max_lines` | `3` | The most lines the text takes; longer text is set smaller to fit |
| `color` | `#FFFFFF` | The text's color: `#RGB`, `#RRGGBB` or `#RRGGBBAA` |
| `stroke` | none | An outline's color, for text over busy art |
| `stroke_width` | `0.08` | The outline's width, in multiples of the size |
| `background` | none | The color of a full-width band behind the text |

A word too wide for `width` is set smaller until it fits. Unknown parameters fail the build, so a
typo does not go unnoticed.

## Limits

- Text is set without complex shaping: scripts whose letters join or reorder, such as Arabic, Hebrew
  and Devanagari, do not come out right, and right-to-left text is not supported.
- Emoji and color fonts are drawn in the text's color, if the font has outlines for them.
- Images and fonts are read whole, up to 64 MB each.

## Development

```sh
go test ./...                    # unit tests, and end to end inside the orc pinned in go.mod
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
```

To try a local build in a project, point the plugin at the file instead of a release:
`text: { path: plugins/text.wasm }`.

## License

[Apache License 2.0](LICENSE). The bundled Noto Sans Bold is under the
[SIL Open Font License 1.1](internal/caption/fonts/OFL.txt); see [NOTICE](NOTICE).
