package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

type httpEndpoint struct {
	server   *http.Server
	listener net.Listener
}

// listenHTTPServers binds every configured listener before workers or HTTP
// goroutines start. A failed metrics bind must not leave a business API running.
func listenHTTPServers(servers ...*http.Server) ([]httpEndpoint, error) {
	endpoints := make([]httpEndpoint, 0, len(servers))
	for i, server := range servers {
		listener, err := net.Listen("tcp", server.Addr)
		if err != nil {
			for _, endpoint := range endpoints {
				_ = endpoint.listener.Close()
			}
			if i == 0 {
				return nil, errors.New("HTTP server failed")
			}
			return nil, errors.New("metrics HTTP server failed")
		}
		endpoints = append(endpoints, httpEndpoint{server: server, listener: listener})
	}
	return endpoints, nil
}

// serveHTTPServers drains all listeners concurrently on shutdown or an
// unexpected serve failure, before run can close shared workers and the pool.
func serveHTTPServers(ctx context.Context, endpoints []httpEndpoint, drainTimeout time.Duration) error {
	if len(endpoints) == 0 {
		return nil
	}
	finished := make(chan error, len(endpoints))
	for _, endpoint := range endpoints {
		go func() { finished <- endpoint.server.Serve(endpoint.listener) }()
	}
	var serveErr error
	remaining := len(endpoints)
	select {
	case <-ctx.Done():
	case err := <-finished:
		serveErr = err
		remaining--
	}

	// Serve can return after Accept fails while accepted requests are still
	// running. Drain that server as well as its peers before releasing the pool.
	shutdown, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()
	var drains sync.WaitGroup
	for _, endpoint := range endpoints {
		drains.Go(func() {
			if endpoint.server.Shutdown(shutdown) != nil {
				_ = endpoint.server.Close()
			}
		})
	}
	for range remaining {
		if err := <-finished; err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr = err
		}
	}
	drains.Wait()
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return errors.New("HTTP server failed")
	}
	return nil
}
