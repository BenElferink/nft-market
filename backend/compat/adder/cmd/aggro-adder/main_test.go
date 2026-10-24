package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/benelferink/nft-market/compat/adder/bridge"
	cardanopb "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
	querypb "github.com/utxorpc/go-codegen/utxorpc/v1beta/query"
	"github.com/utxorpc/go-codegen/utxorpc/v1beta/query/queryconnect"
	syncpb "github.com/utxorpc/go-codegen/utxorpc/v1beta/sync"
	"github.com/utxorpc/go-codegen/utxorpc/v1beta/sync/syncconnect"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

func TestBridgeProcessHelper(t *testing.T) {
	switch os.Getenv("AGGRO_ADDER_PROCESS_TEST") {
	case "child":
		main()
	case "parent":
		cmd := childCommand()
		stdin, err := cmd.StdinPipe()
		if err != nil {
			os.Exit(10)
		}
		cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
		if cmd.Start() != nil {
			os.Exit(11)
		}
		writeStalledCommands(stdin, os.Getenv("AGGRO_ADDER_PROCESS_URL"))
		fmt.Fprintln(os.Stdout, cmd.Process.Pid)
		// Keep the child's stdin open until this parent is actually killed.
		for {
			time.Sleep(time.Hour)
		}
	}
}

func childCommand() *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestBridgeProcessHelper$")
	cmd.Env = append(os.Environ(), "AGGRO_ADDER_PROCESS_TEST=child")
	return cmd
}
func writeStalledCommands(w io.Writer, url string) {
	enc := json.NewEncoder(w)
	for _, q := range []bridge.Request{{Op: "verify", URL: url, Magic: 764824073, KeyHeader: "dmtr-api-key"}, {Op: "open"}, {Op: "next"}, {Op: "next"}} {
		if enc.Encode(q) != nil {
			return
		}
	}
}

type stalledNode struct {
	queryconnect.UnimplementedQueryServiceHandler
	syncconnect.UnimplementedSyncServiceHandler
	started, closed chan struct{}
}

func (n *stalledNode) ReadGenesis(context.Context, *connect.Request[querypb.ReadGenesisRequest]) (*connect.Response[querypb.ReadGenesisResponse], error) {
	return connect.NewResponse(&querypb.ReadGenesisResponse{Config: &querypb.ReadGenesisResponse_Cardano{Cardano: &cardanopb.Genesis{NetworkMagic: 764824073}}}), nil
}
func (n *stalledNode) FollowTip(ctx context.Context, r *connect.Request[syncpb.FollowTipRequest], s *connect.ServerStream[syncpb.FollowTipResponse]) error {
	defer close(n.closed)
	if err := s.Send(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Reset_{Reset_: &syncpb.BlockRef{}}, Tip: &syncpb.BlockRef{Slot: 10000, Hash: make([]byte, 32)}}); err != nil {
		return err
	}
	close(n.started)
	<-ctx.Done()
	return ctx.Err()
}
func stalledServer(n *stalledNode) *httptest.Server {
	mux := http.NewServeMux()
	p, h := queryconnect.NewQueryServiceHandler(n)
	mux.Handle(p, h)
	p, h = syncconnect.NewSyncServiceHandler(n)
	mux.Handle(p, h)
	return httptest.NewServer(h2c.NewHandler(mux, &http2.Server{}))
}

func TestBridgeParentDeathClosesStalledUpstream(t *testing.T) {
	node := &stalledNode{started: make(chan struct{}), closed: make(chan struct{})}
	server := stalledServer(node)
	defer server.Close()
	parent := exec.Command(os.Args[0], "-test.run=^TestBridgeProcessHelper$")
	parent.Env = append(os.Environ(), "AGGRO_ADDER_PROCESS_TEST=parent", "AGGRO_ADDER_PROCESS_URL="+server.URL)
	var pid strings.Builder
	parent.Stdout = &pid
	parent.Stderr = io.Discard
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			parent.Process.Kill()
			parent.Wait()
		}
	})
	select {
	case <-node.started:
	case <-time.After(3 * time.Second):
		t.Fatal("child did not open provider")
	}
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = parent.Wait()
	waited = true
	childPID, err := strconv.Atoi(strings.TrimSpace(pid.String()))
	if err != nil || childPID <= 0 {
		t.Fatal("parent did not publish child PID", pid.String(), err)
	}
	select {
	case <-node.closed:
	case <-time.After(2 * time.Second):
		if p, e := os.FindProcess(childPID); e == nil {
			p.Kill()
		}
		t.Fatal("orphan retained provider after parent stdin disappeared")
	}
}

func TestBridgeChildLifetimeSurvivesStalledInputAndProvider(t *testing.T) {
	node := &stalledNode{started: make(chan struct{}), closed: make(chan struct{})}
	server := stalledServer(node)
	defer server.Close()
	cmd := childCommand()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go writeStalledCommands(stdin, server.URL)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-node.started:
	case <-time.After(3 * time.Second):
		cmd.Process.Kill()
		t.Fatal("child did not open provider")
	}
	// Both the provider and the parent pipe remain open. The child's own timer
	// must terminate it without relying on a parent CommandContext timeout.
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		cmd.Process.Kill()
		<-done
		t.Fatal("child-owned hard lifetime was not enforced")
	}
	select {
	case <-node.closed:
	case <-time.After(time.Second):
		t.Fatal("provider socket survived child lifetime")
	}
}
