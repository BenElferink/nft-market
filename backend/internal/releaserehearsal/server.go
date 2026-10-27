package releaserehearsal

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

func serve(parent context.Context, output io.Writer) error {
	ctx, cancel := context.WithTimeout(parent, serveLimit)
	defer cancel()
	startup, stop := context.WithTimeout(ctx, 25*time.Second)
	fixture, err := openFixture(startup)
	stop()
	if err != nil {
		return errors.New("fixture startup refused")
	}
	defer fixture.pool.Close()
	peer := newPeer()
	defer peer.close()
	control := &controller{fixture: fixture, peer: peer, client: localClient()}
	defer control.client.CloseIdleConnections()
	controlListener, err := net.Listen("tcp", controlAddress)
	if err != nil {
		return errors.New("fixture control unavailable")
	}
	defer controlListener.Close()
	providerListener, err := net.Listen("tcp", providerAddress)
	if err != nil {
		return errors.New("synthetic peer unavailable")
	}
	defer providerListener.Close()
	controlServer := &http.Server{Handler: control.handler(), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096, BaseContext: func(net.Listener) context.Context { return ctx }}
	providerServer := &http.Server{Handler: peer, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096, BaseContext: func(net.Listener) context.Context { return ctx }}
	errorsCh := make(chan error, 2)
	go func() { errorsCh <- controlServer.Serve(controlListener) }()
	go func() { errorsCh <- providerServer.Serve(providerListener) }()
	out := receipt("serve", "none")
	out.Passed = true
	out.Facts.MigrationIdentities = fixture.migrations
	if emit(output, out) != 0 {
		return errors.New("fixture receipt unavailable")
	}
	select {
	case <-ctx.Done():
	case <-errorsCh:
	}
	peer.close()
	shutdown, finish := context.WithTimeout(context.Background(), 3*time.Second)
	defer finish()
	controlServer.Shutdown(shutdown)
	providerServer.Shutdown(shutdown)
	return nil
}

func controlRequestAllowed(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && host == "127.0.0.1" && r.Host == controlAddress && r.URL.RawQuery == "" && r.ContentLength == 0 && r.Header.Get("Transfer-Encoding") == ""
}

func (c *controller) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !controlRequestAllowed(r) {
			http.Error(w, "fixed fixture control required", http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/check/") {
			phase := strings.TrimPrefix(r.URL.Path, "/check/")
			if !phaseAllowed(phase) {
				http.Error(w, "fixed phase required", http.StatusBadRequest)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 2500*time.Millisecond)
			defer cancel()
			writeJSON(w, c.check(ctx, phase))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/disconnect-sql" {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			writeJSON(w, c.disconnect(ctx))
			return
		}
		http.Error(w, "fixed fixture operation required", http.StatusNotFound)
	})
}

const applicationBackends = `datname='aggro_rehearsal' AND client_addr='127.0.0.1'::inet AND backend_type='client backend'
 AND ((usename='aggro_api' AND application_name='aggro:api')
 OR (usename='aggro_indexer' AND application_name='aggro:worker')
 OR (usename='aggro_console_web' AND application_name='aggro:console')
 OR (usename='aggro_console_collector' AND application_name='aggro:collector'))`

func (c *controller) disconnect(ctx context.Context) Receipt {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := receipt("disconnect-sql", "connection-loss-refused")
	if !c.restarted || c.disconnectAt != nil {
		return out
	}
	rows, err := c.fixture.pool.Query(ctx, `SELECT pid,backend_start,usename,application_name FROM pg_stat_activity WHERE `+applicationBackends+` ORDER BY pid LIMIT 17`)
	if err != nil {
		return out
	}
	var targets []backendIdentity
	roles := map[string]bool{}
	for rows.Next() {
		var backend backendIdentity
		if rows.Scan(&backend.pid, &backend.start, &backend.role, &backend.application) != nil {
			rows.Close()
			return out
		}
		targets = append(targets, backend)
		roles[backend.role] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(targets) < 4 || len(targets) > 16 || len(roles) != 4 {
		return out
	}
	// Consume one bounded operation before the first termination, even if a
	// process disappears concurrently. A partial operation is never re-created.
	now := time.Now().UTC()
	c.disconnectAt = &now
	c.targets = targets
	for _, target := range targets {
		var killed bool
		err = c.fixture.pool.QueryRow(ctx, `SELECT pg_terminate_backend(pid,1000) FROM pg_stat_activity WHERE `+applicationBackends+` AND pid=$1 AND backend_start=$2 AND usename=$3 AND application_name=$4`, target.pid, target.start, target.role, target.application).Scan(&killed)
		if err != nil {
			return out
		}
		if killed {
			c.terminated++
		}
	}
	out.Passed = c.terminated == len(targets)
	if out.Passed {
		out.Code = "none"
	}
	out.Facts.DisconnectedTargets = len(targets)
	out.Checks = []Check{{"only-exact-owned-app-backends-targeted", true}, {"all-selected-backends-terminated", out.Passed}}
	return out
}
