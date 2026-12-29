package main

import (
	"net/http"
	"testing"
)

func TestDemoBlocksExternalRequests(t *testing.T) {
	client := &http.Client{Transport: offlineTransport{}}
	if _, err := client.Get("https://example.invalid/"); err == nil {
		t.Fatal("offline transport accepted an outgoing request")
	}
}
