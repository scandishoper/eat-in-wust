//go:build !cgo || !linux

package api

func catalogICUAvailable() bool { return false }

func catalogWordBreaks(string) []string { return nil }

func catalogNativeCollator(string) (func(string, string) int, func()) { return nil, nil }
