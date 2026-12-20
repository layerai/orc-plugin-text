//go:build wasip1

// Command orc-plugin-text is the ORC plugin that sets text onto images with
// real fonts. It serves the image.text recipe: it reads the asset's image and
// fonts from orc's store, draws the copy onto the image and stores the
// result. It makes no network requests, so it asks for no hosts.
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
package main

import (
	"errors"
	"strings"

	"github.com/layerai/orc/sdk"

	"github.com/layerai/orc-plugin-text/internal/caption"
)

// Version is this plugin's version.
const Version = "0.1.0" // x-release-please-version

func init() {
	sdk.Register(sdk.Plugin{
		Description: sdk.Description{
			Name:      "text",
			Version:   Version,
			Types:     []string{"generator"},
			Generator: &sdk.GeneratorInfo{Recipes: []string{"image.text"}},
		},
		Generator: generator{},
	})
}

func main() {}

type generator struct{}

// Submit finishes at once: the work is local, so there is no job.
func (generator) Submit(req sdk.Request) (*sdk.Submission, error) {
	if req.Recipe != "image.text" {
		return nil, sdk.Errorf(sdk.CodeInvalidInput, "unknown recipe %s; this plugin serves image.text", req.Recipe)
	}

	opts, err := caption.ParseOptions(req.Params)
	if err != nil {
		return nil, toSDK(err)
	}

	in, err := gather(req.Inputs)
	if err != nil {
		return nil, toSDK(err)
	}

	out, err := caption.Render(in.image, in.text, in.fonts, opts)
	if err != nil {
		return nil, toSDK(err)
	}

	stored, err := sdk.StorePut(out)
	if err != nil {
		return nil, err
	}

	return &sdk.Submission{Outputs: []sdk.Output{{Ref: stored.Ref, MediaType: "image/png"}}}, nil
}

func (generator) Poll(job string) (*sdk.Status, error) {
	return nil, sdk.Errorf(sdk.CodeNotFound, "unknown job %s: this plugin finishes on submit", job)
}

func (generator) Cancel(string) error {
	return nil
}

// inputs are what the recipe reads from the request.
type inputs struct {
	image []byte
	text  string
	fonts [][]byte
}

// gather reads the image to draw on (the first image of an asset or
// material input), the text (every copy input, a line each) and the fonts
// (font files in any input, in order).
func gather(list []sdk.Input) (inputs, error) {
	var (
		in    inputs
		texts []string
	)

	for _, input := range list {
		if input.Kind == "copy" || (input.Text != "" && len(input.Refs) == 0) {
			texts = append(texts, input.Text)
			continue
		}

		for _, ref := range input.Refs {
			file, _ := input.File(ref)
			wantImage := in.image == nil && input.Kind != "entity"

			// Read only what can be used: the first image of an asset or
			// material, and fonts. An entity's reference images and any
			// video stay unread.
			switch mt := file.MediaType; {
			case strings.HasPrefix(mt, "image/") && !wantImage:
				continue
			case strings.HasPrefix(mt, "image/"), isFontType(mt), mt == "", mt == "application/octet-stream":
			default:
				continue
			}

			data, err := sdk.StoreRead(ref)
			if err != nil {
				return inputs{}, err
			}

			switch {
			case caption.IsFont(data):
				in.fonts = append(in.fonts, data)
			case wantImage:
				in.image = data
			}
		}
	}

	if in.image == nil {
		return inputs{}, sdk.Errorf(sdk.CodeInvalidInput, "image.text needs an image to draw on: give the asset from: an asset or material with an image")
	}
	in.text = strings.Join(texts, "\n")

	return in, nil
}

// toSDK reports a bad request as invalid_input, which orc does not retry.
func toSDK(err error) error {
	var sdkErr *sdk.Error
	if errors.As(err, &sdkErr) {
		return err
	}
	if errors.Is(err, caption.ErrInput) {
		return sdk.Errorf(sdk.CodeInvalidInput, "%s", strings.TrimPrefix(err.Error(), caption.ErrInput.Error()+": "))
	}

	return sdk.Errorf(sdk.CodeInternal, "%v", err)
}

// isFontType reports whether a media type names a font file.
func isFontType(mt string) bool {
	return strings.HasPrefix(mt, "font/") || strings.Contains(mt, "font-sfnt") || strings.Contains(mt, "x-font")
}
