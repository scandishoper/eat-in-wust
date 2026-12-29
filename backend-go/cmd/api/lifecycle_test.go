package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func serveHTTP(ctx context.Context, server *http.Server, listener net.Listener, timeout time.Duration) error {
	return serveHTTPServers(ctx, []httpEndpoint{{server: server, listener: listener}}, timeout)
}

func lifecycleListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

func TestServeHTTPWaitsForInFlightResponseBeforeClosingResources(t *testing.T) {
	listener := lifecycleListener(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, release, draining := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseHandler := sync.OnceFunc(func() { close(release) })
	defer releaseHandler()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		io.WriteString(w, "committed response")
	})}
	t.Cleanup(func() { server.Close() })
	server.RegisterOnShutdown(func() { close(draining) })
	finished := make(chan error, 1)
	go func() { finished <- serveHTTP(ctx, server, listener, 3*time.Second) }()
	response := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 4 * time.Second}
		r, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			response <- err
			return
		}
		defer r.Body.Close()
		body, err := io.ReadAll(r.Body)
		if err == nil && (r.StatusCode != 200 || string(body) != "committed response") {
			err = io.ErrUnexpectedEOF
		}
		response <- err
	}()
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case <-draining:
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown did not start")
	}
	select {
	case err := <-finished:
		t.Fatalf("server returned before handler finished: %v", err)
	default:
	}
	releaseHandler()
	select {
	case err := <-response:
		if err != nil {
			t.Fatal("in-flight response was interrupted", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("request did not drain")
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("server failed to finish shutdown")
	}
}

func TestServeHTTPClosesHungRequestsAtDrainDeadline(t *testing.T) {
	listener := lifecycleListener(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, canceled := make(chan struct{}), make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(canceled) })}
	t.Cleanup(func() { server.Close() })
	finished := make(chan error, 1)
	go func() { finished <- serveHTTP(ctx, server, listener, 25*time.Millisecond) }()
	response := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 4 * time.Second}
		r, err := client.Get("http://" + listener.Addr().String())
		if r != nil {
			r.Body.Close()
		}
		response <- err
	}()
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("hung request prevented bounded exit")
	}
	select {
	case <-canceled:
	case <-time.After(4 * time.Second):
		t.Fatal("forced close did not cancel request context")
	}
	select {
	case err := <-response:
		if err == nil {
			t.Fatal("hung request completed successfully after forced close")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("client connection remained open")
	}
}

func TestServeHTTPUnexpectedListenerFailureReturnsWithoutWaitingForSignal(t *testing.T) {
	listener := lifecycleListener(t)
	listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- serveHTTP(ctx, &http.Server{}, listener, time.Second) }()
	select {
	case err := <-finished:
		if err == nil || !strings.Contains(err.Error(), "HTTP server failed") {
			t.Fatal("unexpected serve failure was not reported", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("failed listener leaked a signal waiter")
	}
}

func TestMetricsBindFailureReleasesBusinessListener(t *testing.T) {
	reservedAPI := lifecycleListener(t)
	apiAddress := reservedAPI.Addr().String()
	reservedAPI.Close()
	occupiedMetrics := lifecycleListener(t)
	endpoints, err := listenHTTPServers(
		&http.Server{Addr: apiAddress},
		&http.Server{Addr: occupiedMetrics.Addr().String()},
	)
	if err == nil || !strings.Contains(err.Error(), "metrics HTTP server failed") || len(endpoints) != 0 {
		t.Fatalf("metrics bind failure was not reported atomically: %v %d", err, len(endpoints))
	}
	listener, err := net.Listen("tcp", apiAddress)
	if err != nil {
		t.Fatal("failed metrics startup retained the business listener", err)
	}
	listener.Close()
}

func TestServeHTTPServersWaitsForBothListenersToDrain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var endpoints []httpEndpoint
	var entered, draining []chan struct{}
	var release []func()
	var responses []chan error
	client := &http.Client{Timeout: 5 * time.Second}
	for _, name := range []string{"business", "metrics"} {
		started, shutdown, unblock := make(chan struct{}), make(chan struct{}), make(chan struct{})
		entered, draining = append(entered, started), append(draining, shutdown)
		releaseHandler := sync.OnceFunc(func() { close(unblock) })
		defer releaseHandler()
		release = append(release, releaseHandler)
		listener := lifecycleListener(t)
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-unblock
			w.WriteHeader(http.StatusAccepted)
			io.WriteString(w, name+" complete")
		})}
		server.RegisterOnShutdown(func() { close(shutdown) })
		t.Cleanup(func() { server.Close() })
		endpoints = append(endpoints, httpEndpoint{server: server, listener: listener})
		result := make(chan error, 1)
		responses = append(responses, result)
		go func() {
			response, err := client.Get("http://" + listener.Addr().String())
			if err == nil {
				defer response.Body.Close()
				var body []byte
				body, err = io.ReadAll(response.Body)
				if err == nil && (response.StatusCode != http.StatusAccepted || string(body) != name+" complete") {
					err = io.ErrUnexpectedEOF
				}
			}
			result <- err
		}()
	}
	finished := make(chan error, 1)
	go func() { finished <- serveHTTPServers(ctx, endpoints, 3*time.Second) }()
	for _, started := range entered {
		select {
		case <-started:
		case <-time.After(4 * time.Second):
			t.Fatal("one of the two listeners did not receive its request")
		}
	}
	cancel()
	for _, shutdown := range draining {
		select {
		case <-shutdown:
		case <-time.After(4 * time.Second):
			t.Fatal("listeners were not shut down concurrently")
		}
	}
	select {
	case err := <-finished:
		t.Fatalf("resources could close before either listener drained: %v", err)
	default:
	}
	// Both handlers have the same lifetime as the shared pool. Completing one
	// listener cannot permit run to close that pool while the other is active.
	for i := range release {
		release[i]()
		select {
		case err := <-responses[i]:
			if err != nil {
				t.Fatal("a draining response was interrupted", err)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("a draining response did not finish")
		}
		if i == 0 {
			select {
			case err := <-finished:
				t.Fatalf("first listener returned before the second drained: %v", err)
			default:
			}
		}
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("two-listener shutdown did not complete")
	}
}

type failAfterFirstAccept struct {
	net.Listener
	stop     <-chan struct{}
	accepted bool
}

func (l *failAfterFirstAccept) Accept() (net.Conn, error) {
	if !l.accepted {
		l.accepted = true
		return l.Listener.Accept()
	}
	<-l.stop
	return nil, errors.New("permanent accept failure")
}

func TestServeHTTPServersDrainsFailedListenerAndStopsItsPeer(t *testing.T) {
	peer := lifecycleListener(t)
	fail, entered, release, peerShutdown := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	stopAccept := sync.OnceFunc(func() { close(fail) })
	defer stopAccept()
	finishRequest := sync.OnceFunc(func() { close(release) })
	defer finishRequest()
	failed := &failAfterFirstAccept{Listener: lifecycleListener(t), stop: fail}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})}
	defer server.Close()
	other := &http.Server{}
	other.RegisterOnShutdown(func() { close(peerShutdown) })
	endpoints := []httpEndpoint{{server: other, listener: peer}, {server: server, listener: failed}}
	finished := make(chan error, 1)
	go func() { finished <- serveHTTPServers(context.Background(), endpoints, 3*time.Second) }()
	response := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 4 * time.Second}
		r, err := client.Get("http://" + failed.Addr().String())
		if err == nil {
			r.Body.Close()
			if r.StatusCode != http.StatusNoContent {
				err = errors.New("unexpected response status")
			}
		}
		response <- err
	}()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("request did not start")
	}
	stopAccept()
	select {
	case <-peerShutdown:
	case <-time.After(2 * time.Second):
		t.Fatal("listener failure did not stop the peer while draining")
	}
	select {
	case <-finished:
		t.Fatal("listener failure returned while a request still needed shared resources")
	case <-time.After(100 * time.Millisecond):
	}
	finishRequest()
	if err := <-response; err != nil {
		t.Fatal("in-flight response was interrupted", err)
	}
	select {
	case err := <-finished:
		if err == nil || !strings.Contains(err.Error(), "HTTP server failed") {
			t.Fatal("the unexpected listener failure was not reported", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("a failed metrics listener left its peer running")
	}
	connection, err := net.DialTimeout("tcp", peer.Addr().String(), time.Second)
	if err == nil {
		connection.Close()
		t.Fatal("the healthy peer still accepts connections after the other failed")
	}
}
