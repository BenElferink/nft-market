package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

// The API reads the broker-maintained row end to end: absent row first (explicit
// nulls, venues still returned), then a row written by the broker refresh.
func TestProtocolEndpointReadsBrokerRollupEndToEnd(t *testing.T) {
	db, ctx := integrationDB(t), context.Background()
	s := &Server{DB: db, Config: config.Config{Public: config.Public{Network: "mainnet"}}}
	get := func() string {
		t.Helper()
		r := httptest.NewRequest("GET", "https://api.example/protocol", nil)
		r.Pattern = "GET /protocol"
		w := httptest.NewRecorder()
		s.wrap(s.protocolOverview, 0)(w, r)
		if w.Code != 200 {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	var wire struct {
		Chains []struct {
			Tip    map[string]any   `json:"tip"`
			Venues []map[string]any `json:"venues"`
		} `json:"chains"`
	}
	body := get()
	if err := json.Unmarshal([]byte(body), &wire); err != nil || wire.Chains[0].Tip["status"] != "unavailable" || wire.Chains[0].Tip["observedSlot"] != nil || len(wire.Chains[0].Venues) != len(protocolVenues) || wire.Chains[0].Venues[0]["liquidity"] != nil || wire.Chains[0].Venues[0]["status"] != "pending" {
		t.Fatalf("absent row: %s", body)
	}
	// Broker side: a live chain-source observation, a history cursor and one aggregate.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	hash := strings.Repeat("a", 64)
	metrics := `{"schemaVersion":1,"chainTip":{"slot":9000,"blockHash":"` + hash + `","observedAt":"` + now + `"}}`
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO operations.worker_processes(process_id,network,observed_at,metrics) VALUES('p1','mainnet',clock_timestamp(),$1::jsonb)`, []any{metrics}},
		{`INSERT INTO operations.worker_leases(name,owner,fence,lease_until) VALUES('chain-source:mainnet','p1',1,clock_timestamp()+interval '1 minute')`, nil},
		{`INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',4,120,$1,'watch',100,1)`, []any{hash}},
	} {
		if _, err := db.Pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RefreshProtocolFacts(ctx, "mainnet", time.Now()); err != nil {
		t.Fatal(err)
	}
	if wrote, err := db.RefreshProtocolLiquidity(ctx, "mainnet", time.Minute, time.Now()); err != nil || !wrote {
		t.Fatalf("liquidity: %v %v", wrote, err)
	}
	// The 5 s memo may hold the earlier snapshot; a fresh server reads the new row.
	s = &Server{DB: db, Config: s.Config}
	body = get()
	wire.Chains = nil
	if err := json.Unmarshal([]byte(body), &wire); err != nil {
		t.Fatal(err)
	}
	tip := wire.Chains[0].Tip
	if tip["status"] != "ok" || tip["observedSlot"] != "9000" || tip["stableTargetSlot"] != "6840" || tip["coveredSlot"] != "100" || tip["distanceSlots"] != "6740" {
		t.Fatalf("tip from row: %v", tip)
	}
	if wire.Chains[0].Venues[0]["liquidity"] == nil || strings.Contains(body, hash) {
		t.Fatalf("liquidity missing or block hash leaked: %s", body)
	}
}
