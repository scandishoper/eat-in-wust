package api

import (
	"bytes"
	"errors"
	"image"
)

var errTestImageTooLarge = errors.New("image exceeds test service pixel limit")

// InitMediaProcessor initializes process-wide image resources before listeners
// open. Call the returned cleanup after HTTP shutdown; legacy needs no resources.
func InitMediaProcessor(backend string) (func(), error) {
	switch backend {
	case "", "legacy":
		return func() {}, nil
	case "vips":
		return mediaVipsStartup()
	default:
		return nil, errors.New("invalid MEDIA_IMAGE_BACKEND")
	}
}

func (a *App) processMediaImage(input []byte) (mediaVariants, error) {
	// Small test hosts cannot always allocate the full decoded image even
	// when its compressed bytes meet the upload limit.
	if max := a.Config.TestMediaMaxPixels; a.Config.Environment == "test" && max > 0 {
		if len(input) > mediaMaxUpload || mediaMime(input) == "" {
			return mediaVariants{}, errors.New("invalid image")
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(input))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return mediaVariants{}, errors.New("invalid image dimensions")
		}
		if int64(cfg.Width) > max/int64(cfg.Height) {
			return mediaVariants{}, errTestImageTooLarge
		}
	}
	switch a.Config.MediaImageBackend {
	case "", "legacy":
		return mediaProcess(input)
	case "vips":
		return mediaProcessVips(input)
	default:
		return mediaVariants{}, errors.New("invalid MEDIA_IMAGE_BACKEND")
	}
}
