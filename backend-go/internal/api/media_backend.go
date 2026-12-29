package api

import "errors"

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
	switch a.Config.MediaImageBackend {
	case "", "legacy":
		return mediaProcess(input)
	case "vips":
		return mediaProcessVips(input)
	default:
		return mediaVariants{}, errors.New("invalid MEDIA_IMAGE_BACKEND")
	}
}
