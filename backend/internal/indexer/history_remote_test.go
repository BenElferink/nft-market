package indexer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
)

type remoteHistoryProof struct {
	provider.Remote
	point     provider.Point
	canonical bool
	err       error
	calls     int
}

func (p *remoteHistoryProof) CanonicalPoint(_ context.Context, point provider.Point) (bool, error) {
	p.point = point
	p.calls++
	return p.canonical, p.err
}

func TestRemoteHistoryProofDistinguishesOutageFromFork(t *testing.T) {
	e := integrationEngine(t)
	defer e.Close()
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.Public.Network = "mainnet"
	seedHistoryCursor(t, e, 100)
	ctx := context.Background()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash,enabled,health) VALUES('remote-proof','mainnet',1,$1,true,'healthy')`, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	remote := &remoteHistoryProof{canonical: true}
	e.Provider.Remote = remote
	point, err := e.historyPoint(ctx)
	if err != nil || point != remote.point || point.Slot != 100 || remote.calls != 1 || e.historyProof.session != nil {
		t.Fatalf("remote proof: %v %v", point, err)
	}
	remote.err = provider.ErrAdmissionUnavailable
	if _, err = e.historyPoint(ctx); !errors.Is(err, provider.ErrAdmissionUnavailable) {
		t.Fatal(err)
	}
	var health string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT health FROM loyalty_programs WHERE id='remote-proof'`).Scan(&health); err != nil || health != "healthy" {
		t.Fatal("outage suspended accounting", health, err)
	}
	remote.err = nil
	remote.canonical = false
	if _, err = e.historyPoint(ctx); err == nil {
		t.Fatal("noncanonical point accepted")
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT health FROM loyalty_programs WHERE id='remote-proof'`).Scan(&health); err != nil || health != "suspended" {
		t.Fatal("fork did not suspend accounting", health, err)
	}
	calls := remote.calls
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET watch_hash='changed'`); err != nil {
		t.Fatal(err)
	}
	if _, err = e.historyPoint(ctx); err == nil || remote.calls != calls {
		t.Fatal("changed watch reached broker", err)
	}
}
