//go:build !libvips

package api

import "errors"

func mediaVipsStartup() (func(), error) {
	return nil, errors.New("MEDIA_IMAGE_BACKEND=vips requires the libvips build tag")
}

func mediaProcessVips([]byte) (mediaVariants, error) {
	return mediaVariants{}, errors.New("libvips backend unavailable")
}
