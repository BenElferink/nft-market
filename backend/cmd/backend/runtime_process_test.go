package main

import (
	"bytes"
	"context"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/serverruntime"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestHTTPRuntimeProcessHelper(t *testing.T) {
	if os.Getenv("NFT189_HTTP_HELPER") != "1" {
		t.Skip("subprocess fixture only")
	}
	// Test-only composition: real public handlers and lifecycle, guarded local SQL.
	// It does not call production Render bootstrap or prove private-network routing.
	address, err := config.ListenAddress(os.Getenv("PORT"), os.Getenv("LISTEN"), ":8080")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	db := &store.DB{Pool: testdb.OpenExisting(t)}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	c := config.Config{Public: config.Public{Network: "mainnet"}, KupoURL: os.Getenv("KUPO_URL"), OgmiosURL: os.Getenv("OGMIOS_URL")}
	service := &api.Server{DB: db, Provider: provider.New(c), Config: c}
	err = serverruntime.Run(ctx, renderHTTP(address, service.Handler()), serverruntime.Options{DrainTimeout: time.Second})
	db.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
func runtimeProcess(t *testing.T, database, port, listen, provider string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-test.run=^TestHTTPRuntimeProcessHelper$")
	cmd.Env = []string{"NFT189_HTTP_HELPER=1", "TEST_DATABASE_URL=" + database, "PORT=" + port, "LISTEN=" + listen, "NETWORK=mainnet", "HTTP_DRAIN_TIMEOUT_SECONDS=1", "RUNTIME_STARTUP_TIMEOUT_SECONDS=2", "KUPO_URL=" + provider, "OGMIOS_URL=" + provider}
	for _, name := range []string{"PATH", "TMPDIR", "HOME"} {
		if value := os.Getenv(name); value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	output := &bytes.Buffer{}
	cmd.Stdout = output
	cmd.Stderr = output
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return cmd, output
}
func TestAPIHTTPFixtureColdStartSQLReadinessAndSIGTERM(t *testing.T) {
	_ = testdb.Open(t) // parent owns the fresh fixture and serial lock
	raw := os.Getenv("TEST_DATABASE_URL")
	var providerCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { providerCalls.Add(1); w.WriteHeader(500) }))
	defer upstream.Close()
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := reserved.Addr().(*net.TCPAddr).Port
	_ = reserved.Close()
	cmd, output := runtimeProcess(t, raw, strconv.Itoa(port), "", upstream.URL)
	client := &http.Client{Timeout: 500 * time.Millisecond}
	origin := "http://127.0.0.1:" + strconv.Itoa(port)
	deadline := time.Now().Add(5 * time.Second)
	for {
		response, e := client.Get(origin + "/health/live")
		if e == nil {
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
			if response.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatal("API HTTP fixture did not start", output.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 20)
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := client.Get(origin + "/health/ready")
			if err != nil {
				failures <- err
				return
			}
			defer r.Body.Close()
			io.Copy(io.Discard, r.Body)
			if r.StatusCode != 200 {
				failures <- fmt.Errorf("readiness status%d", r.StatusCode)
			}
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	client.CloseIdleConnections()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("SIGTERM did not exit cleanly", err, output.String())
		}
	case <-time.After(4 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("SIGTERM exceeded bounded HTTP lifecycle")
	}
	if providerCalls.Load() != 0 {
		t.Fatal("startup/readiness consumed scarce provider quota", providerCalls.Load())
	}
	response, err := client.Get(origin + "/health/live")
	if err == nil {
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		t.Fatal("terminated runtime retained its listener")
	}
}
func TestHTTPFixtureMalformedPortAndConflictingListenFailBeforeSQL(t *testing.T) {
	for _, tc := range []struct{ port, listen string }{{"bad", ""}, {"0", ""}, {"8080", ":8081"}, {"8080", "127.0.0.1:8080"}} {
		t.Run(tc.port+tc.listen, func(t *testing.T) {
			cmd, output := runtimeProcess(t, "postgresql://invalid@forbidden.invalid/no_io", tc.port, tc.listen, "")
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err == nil || !bytes.Contains(output.Bytes(), []byte("PORT")) {
					t.Fatalf("invalid binding did not fail at ingress validation: %v %s", err, output.String())
				}
			case <-time.After(3 * time.Second):
				_ = cmd.Process.Kill()
				<-done
				t.Fatal("invalid binding reached blocking network startup", output.String())
			}
		})
	}
}
