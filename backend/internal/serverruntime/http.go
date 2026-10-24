// Package serverruntime owns bounded HTTP lifecycle, not application policy.
package serverruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

type Options struct {
	DrainTimeout     time.Duration
	ReadinessTimeout time.Duration
	TLSCert, TLSKey  string
	CleanupTimeout   time.Duration
	Cleanup          func(context.Context) error
}

func Run(ctx context.Context, server *http.Server, opts Options) error {
	if (opts.TLSCert == "") != (opts.TLSKey == "") {
		return errors.Join(errors.New("HTTP TLS certificate and key must be configured together"), cleanup(opts))
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return errors.Join(err, cleanup(opts))
	}
	return Serve(ctx, server, listener, opts)
}

// Serve preserves accepted request contexts through the graceful interval.
// Forced closure cancels unfinished requests and never retries their intent.
func Serve(ctx context.Context, server *http.Server, listener net.Listener, opts Options) (returnErr error) {
	defer listener.Close()
	defer func() { returnErr = errors.Join(returnErr, cleanup(opts)) }()
	if opts.DrainTimeout <= 0 || opts.DrainTimeout > 35*time.Second {
		return errors.New("invalid HTTP drain timeout")
	}
	if opts.ReadinessTimeout == 0 {
		opts.ReadinessTimeout = 2 * time.Second
	}
	if opts.ReadinessTimeout < time.Millisecond || opts.ReadinessTimeout > 2*time.Second {
		return errors.New("invalid readiness timeout")
	}
	requests, cancelRequests := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRequests()
	var draining atomic.Bool
	handler := server.Handler
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health/ready" {
			if draining.Load() {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]bool{"ok": false})
				return
			}
			ready, cancel := context.WithTimeout(r.Context(), opts.ReadinessTimeout)
			defer cancel()
			r = r.WithContext(ready)
		}
		handler.ServeHTTP(w, r)
	})
	server.BaseContext = func(net.Listener) context.Context { return requests }
	done := make(chan error, 1)
	go func() {
		if opts.TLSCert != "" {
			done <- server.ServeTLS(listener, opts.TLSCert, opts.TLSKey)
		} else {
			done <- server.Serve(listener)
		}
	}()
	var serveErr error
	select {
	case serveErr = <-done:
		cancelRequests()
		_ = server.Close()
	case <-ctx.Done():
		draining.Store(true)
		drain, cancel := context.WithTimeout(context.Background(), opts.DrainTimeout)
		serveErr = server.Shutdown(drain)
		cancel()
		cancelRequests()
		if serveErr != nil {
			_ = server.Close()
		}
		<-done
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}

	return serveErr
}

func cleanup(opts Options) error {
	if opts.Cleanup == nil {
		return nil
	}
	timeout := opts.CleanupTimeout
	if timeout == 0 {
		timeout = time.Second
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- opts.Cleanup(cleanupCtx) }()
	select {
	case err := <-result:
		return err
	case <-cleanupCtx.Done():
		return errors.New("HTTP resource cleanup exceeded shutdown bound")
	}
}
