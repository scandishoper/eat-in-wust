package api

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var errTestExchangeBusy = errors.New("test login throttled")
var testSubject = regexp.MustCompile("^[0-9a-f]{64}$")

func (a *App) useTestExchange() bool {
	return a.Config.Environment == "test" && a.Config.TestExchangeSocket != ""
}

// The test API has no provider credentials or network access. Its only input to
// the local exchange is a one-use code. Never follow redirects or retry a code.
func exchangeTestCode(ctx context.Context, socket, code string) (Identity, error) {
	client := &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DisableKeepAlives:      true,
			DisableCompression:     true,
			MaxResponseHeaderBytes: 4096,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/exchange", strings.NewReader(code))
	if err != nil {
		return Identity{}, errWeChatUnavailable
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		return Identity{}, errWeChatUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return Identity{}, errWeChatInvalid
	case http.StatusTooManyRequests:
		return Identity{}, errTestExchangeBusy
	case http.StatusOK:
		id, err := io.ReadAll(io.LimitReader(resp.Body, 65))
		if err == nil && testSubject.Match(id) {
			return Identity{OpenID: "test_" + string(id)}, nil
		}
	}
	return Identity{}, errWeChatUnavailable
}
