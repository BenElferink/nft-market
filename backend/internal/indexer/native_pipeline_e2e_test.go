package indexer_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/coder/websocket"
)

type nativePoint struct {
	Slot int64  `json:"slot"`
	Hash string `json:"hash"`
}
type nativePeerState struct {
	Genesis int           `json:"genesis"`
	Opened  int           `json:"opened"`
	Closed  int           `json:"closed"`
	Points  []nativePoint `json:"points"`
	Next    nativePoint   `json:"next"`
}

func startNativePeer(t *testing.T, executable string, wire []byte, mode string) (string, func() nativePeerState) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
	cmd := exec.CommandContext(ctx, executable)
	cmd.Env = []string{"LANG=C"}
	cmd.Stdin = bytes.NewReader(store.JSON(store.Document{"native": wire, "mode": mode}))
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case err := <-done:
			if err != nil {
				t.Error("fixture peer exit:", err)
			}
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Error("fixture peer required hard kill")
		}
		cancel()
	})
	ready := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(io.LimitReader(stdout, 4096))
		s.Buffer(make([]byte, 512), 4096)
		var d struct {
			URL string `json:"url"`
		}
		if s.Scan() && json.Unmarshal(s.Bytes(), &d) == nil {
			ready <- d.URL
		} else {
			ready <- ""
		}
	}()
	var endpoint string
	select {
	case endpoint = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture peer readiness deadline")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Path != "" || u.RawQuery != "" || u.User != nil {
		t.Fatal("invalid loopback peer endpoint")
	}
	client := &http.Client{Timeout: 2 * time.Second}
	return endpoint, func() nativePeerState {
		t.Helper()
		r, err := client.Get(endpoint + "/fixture-state")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var s nativePeerState
		if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&s) != nil {
			t.Fatal("invalid peer state")
		}
		return s
	}
}

func nativeProof(t *testing.T, previous, current, successor nativePoint, wrong bool, fallback *indexer.Block) (string, func() []nativePoint) {
	t.Helper()
	var mu sync.Mutex
	var points []nativePoint
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		nextBlock := 0
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var q struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params struct {
					Points []struct {
						Slot int64  `json:"slot"`
						ID   string `json:"id"`
					} `json:"points"`
				} `json:"params"`
			}
			if json.Unmarshal(raw, &q) != nil {
				t.Error("malformed proof request")
				return
			}
			var result any
			switch q.Method {
			case "queryNetwork/genesisConfiguration":
				result = store.Document{"networkMagic": 764824073}
			case "findIntersection":
				if len(q.Params.Points) != 1 {
					t.Error("non-exact proof request")
					return
				}
				p := nativePoint{q.Params.Points[0].Slot, q.Params.Points[0].ID}
				if p != previous && p != current && p != successor {
					t.Error("unknown synthetic proof point")
					return
				}
				mu.Lock()
				points = append(points, p)
				mu.Unlock()
				intersection := any(store.Document{"slot": p.Slot, "id": p.Hash})
				if wrong {
					intersection = "origin"
				}
				result = store.Document{"intersection": intersection, "tip": store.Document{"slot": current.Slot + indexer.StabilitySlots, "id": strings.Repeat("d", 64)}}
			case "nextBlock":
				if fallback == nil {
					t.Error("unexpected Ogmios ingestion fallback")
					return
				}
				txs := []any{}
				for _, tx := range fallback.Transactions {
					txs = append(txs, tx)
				}
				block := store.Document{"height": fallback.Height, "slot": fallback.Slot, "id": fallback.Hash, "ancestor": fallback.Ancestor, "transactions": txs}
				if nextBlock > 0 {
					block = store.Document{"height": fallback.Height + 1, "slot": fallback.Slot + 1, "id": strings.Repeat("f", 64), "ancestor": fallback.Hash, "transactions": []any{}}
				}
				result = store.Document{"direction": "forward", "block": block, "tip": store.Document{"slot": fallback.Slot + indexer.StabilitySlots}}
				nextBlock++
			default:
				t.Error("unexpected provider call:", q.Method)
				return
			}
			if conn.Write(ctx, websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q.ID, "result": result})) != nil {
				return
			}
		}
	}))
	t.Cleanup(s.Close)
	return s.URL, func() []nativePoint { mu.Lock(); defer mu.Unlock(); return append([]nativePoint(nil), points...) }
}

// The peer and bridge are independently compiled from compat/adder. This opt-in
// test never imports that module and never uses a fake bridge executable.
func TestNativeAdderProjectionREST(t *testing.T) {
	bridge, peer := os.Getenv("NATIVE_ADDER_BINARY"), os.Getenv("NATIVE_ADDER_FIXTURE_PEER")
	if bridge == "" && peer == "" {
		t.Skip("run scripts/test-native-projection.sh for the real isolated Adder/SQL/REST integration")
	}
	for _, p := range []string{bridge, peer} {
		st, err := os.Stat(p)
		if err != nil || !filepath.IsAbs(p) || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
			t.Fatal("both absolute native executables are required")
		}
	}
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Fatal("native integration requires disposable PostgreSQL18; it must not skip")
	}
	for _, kind := range []string{"quota-genesis", "quota-open", "quota-after-reset", "quota-after-apply", "valid", "sql-failure", "wrong-network", "malformed-native", "wrong-proof", "not-found", "not-found-after-reset", "not-found-after-apply", "unavailable"} {
		t.Run(kind, func(t *testing.T) {
			db := &store.DB{Pool: testdb.Open(t)}
			o, b, expected := indexer.NativePipelineFixture(t)
			wire, err := cbor.Encode([]any{o.BlockType, cbor.RawMessage(o.Original.CBOR)})
			if err != nil {
				t.Fatal(err)
			}
			previous, current := nativePoint{b.Slot - 1, b.Ancestor}, nativePoint{b.Slot, b.Hash}
			mode := kind
			if mode == "sql-failure" || mode == "wrong-proof" {
				mode = "valid"
			}
			endpoint, state := startNativePeer(t, peer, wire, mode)
			var fallback *indexer.Block
			if kind == "unavailable" {
				copy := b
				copy.Transactions = []store.Document{expected}
				fallback = &copy
			}
			successor := state().Next
			if successor.Slot != current.Slot+1 || !cardano.Hash.MatchString(successor.Hash) || successor.Hash == current.Hash {
				t.Fatal("invalid synthetic successor", successor)
			}
			proof, proofs := nativeProof(t, previous, current, successor, kind == "wrong-proof", fallback)
			// These qualification flags admit this controlled loopback peer only.
			// They are not a receipt or configuration for any hosted provider.
			cfg := config.Config{HistorySource: "adder", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: proof, UTxORPCURL: endpoint, UTxORPCKeyHeader: "dmtr-api-key", AdderBridgePath: bridge, UTxORPCOriginalCBOR: true, UTxORPCMeteringVerified: true}
			e := indexer.NativePipelineEngine(t, db, cfg, b, true)
			if strings.HasPrefix(kind, "quota-") {
				e.Provider.ConfigureAdmission(db)
			}
			initial := nativeProjectionSnapshot(t, context.Background(), db)
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			if kind == "sql-failure" {
				_, err = db.Pool.Exec(ctx, `CREATE FUNCTION public.fail_native_fixture() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture SQL rejection'; END $$; CREATE TRIGGER fail_native_fixture BEFORE INSERT ON chain_history_transactions FOR EACH ROW EXECUTE FUNCTION public.fail_native_fixture()`)
				if err != nil {
					t.Fatal(err)
				}
			}
			err = indexer.NativePipelineDiscover(t, ctx, e)
			if kind == "unavailable" {
				if err != nil {
					t.Fatal("real transport outage did not retain fallback", err)
				}
				verifyNativeProjection(t, ctx, db, b, expected, unitForNativeFixture(), false)
				s := state()
				if s.Genesis != 1 || s.Opened != 1 || s.Closed != 1 || !reflect.DeepEqual(s.Points, []nativePoint{previous}) || !reflect.DeepEqual(proofs(), []nativePoint{previous, previous, previous}) {
					t.Fatal("fallback did not freshly prove the same durable point", s, proofs())
				}
				verifyNativeREST(t, db, e, cfg, unitForNativeFixture(), b.Slot)
				t.Log("real Adder Unavailable -> fresh exact-point Ogmios fallback -> SQL/REST; original components remain unknown")
				return
			}
			if strings.HasPrefix(kind, "quota-") {
				delay, retryable := provider.AdmissionRetryDelay(err)
				if !retryable || delay != 30*time.Second || errors.Is(err, provider.ErrChainSourceUnavailable) || errors.Is(err, provider.ErrChainSourceYield) || strings.Contains(err.Error(), "private-provider-key-canary") {
					t.Fatal("quota lost bounded non-fallback backpressure", err, delay)
				}
				var remaining float64
				var owners int
				if qerr := db.Pool.QueryRow(ctx, `SELECT extract(epoch FROM cooldown_until-clock_timestamp())::double precision, (SELECT count(*) FROM provider_admission_ports WHERE provider='utxorpc' AND lease_owner<>'') FROM provider_admission_ports WHERE provider='utxorpc'`).Scan(&remaining, &owners); qerr != nil || remaining < 25 || remaining > 30 || owners != 0 {
					t.Fatal("quota cooldown or owned process cleanup missing", qerr, remaining, owners)
				}
				before := state()
				replacement := provider.New(cfg)
				replacement.ConfigureAdmission(db)
				release, blocked := replacement.AcquireAdmission(provider.WithAdmissionClass(ctx, provider.AdmissionIngestion), "utxorpc")
				if release != nil {
					release()
				}
				if _, ok := provider.AdmissionRetryDelay(blocked); !ok || !reflect.DeepEqual(state(), before) {
					t.Fatal("new replica bypassed shared UTxORPC cooldown", blocked)
				}
				expectedOpens := 1
				if kind == "quota-genesis" {
					expectedOpens = 0
				}
				if before.Genesis != 1 || before.Opened != expectedOpens || before.Closed != expectedOpens || !reflect.DeepEqual(proofs(), []nativePoint{previous}) {
					t.Fatal("quota caused replay, extra proof, fallback or leaked stream", before, proofs())
				}
			}
			if strings.HasPrefix(kind, "not-found") {
				if !errors.Is(err, provider.ErrChainSourceEvidence) || errors.Is(err, provider.ErrChainSourceUnavailable) || strings.Contains(err.Error(), "private-provider-key-canary") {
					t.Fatal("explicit history rejection lost its safe non-fallback category", err)
				}
				s := state()
				if s.Genesis != 1 || s.Opened != 1 || s.Closed != 1 || !reflect.DeepEqual(proofs(), []nativePoint{previous}) {
					t.Fatal("rejected history caused extra opens or fallback proofs", s, proofs())
				}
			}
			if kind != "valid" {
				if after := nativeProjectionSnapshot(t, ctx, db); !bytes.Equal(initial, after) {
					t.Fatal("failed pull changed durable projection snapshot")
				}
				if err == nil {
					t.Fatal("invalid native input/SQL failure accepted")
				}
				var height int64
				var hash string
				var txs, records, assets int
				if qerr := db.Pool.QueryRow(ctx, `SELECT height,block_hash,(SELECT count(*) FROM chain_history_transactions),(SELECT count(*) FROM evidence_archive_records),(SELECT count(*) FROM assets) FROM chain_history_cursor WHERE chain='cardano'`).Scan(&height, &hash, &txs, &records, &assets); qerr != nil || height != b.Height-1 || hash != b.Ancestor || txs != 0 || records != 0 || assets != 0 {
					t.Fatal("failed pull changed durable projection", qerr, height, hash, txs, records, assets)
				}
				s := state()
				if s.Opened != s.Closed {
					t.Fatal("loopback handler still active after failed pull", s)
				}
				if kind == "wrong-proof" && (s.Genesis != 0 || s.Opened != 0) {
					t.Fatal("native child contacted before independent proof", s)
				}
				if kind == "wrong-network" && (s.Genesis != 1 || s.Opened != 0) {
					t.Fatal("wrong native network opened FollowTip", s)
				}
				if kind != "sql-failure" {
					return
				}
				if _, err = db.Pool.Exec(ctx, `DROP TRIGGER fail_native_fixture ON chain_history_transactions; DROP FUNCTION public.fail_native_fixture()`); err != nil {
					t.Fatal(err)
				}
				if err = indexer.NativePipelineDiscover(t, ctx, e); err != nil {
					t.Fatal("fresh SQL retry:", err)
				}
			} else if err != nil {
				t.Fatal("native discovery:", err)
			}
			unit := unitForNativeFixture()
			verifyNativeProjection(t, ctx, db, b, expected, unit, true)
			before := nativeProjectionSnapshot(t, ctx, db)
			e.Close()
			// A new engine/source/process must read SQL's committed point. Replaying
			// the same original block must not increment mint supply or outbox rows.
			restarted := indexer.NativePipelineEngine(t, db, cfg, b, false)
			err = indexer.NativePipelineDiscover(t, ctx, restarted)
			if err != nil {
				t.Fatal("bounded duplicate replay:", err)
			}
			if after := nativeProjectionSnapshot(t, ctx, db); !bytes.Equal(before, after) {
				t.Fatal("duplicate restart changed durable projection")
			}
			verifyNativeProjection(t, ctx, db, b, expected, unit, true)
			want := []nativePoint{previous, current}
			if kind == "sql-failure" {
				want = []nativePoint{previous, previous, current}
			}
			wantProofs := []nativePoint{previous, successor, current, successor}
			if kind == "sql-failure" {
				wantProofs = []nativePoint{previous, successor, previous, successor, current, successor}
			}
			s := state()
			if s.Genesis != len(want) || s.Opened != len(want) || s.Closed != s.Opened || !reflect.DeepEqual(s.Points, want) || !reflect.DeepEqual(proofs(), wantProofs) {
				t.Fatal("exact restart points/loopback request bounds differ", s, proofs(), want)
			}
			verifyNativeREST(t, db, restarted, cfg, unit, b.Slot)
			t.Logf("real isolated Adder -> original CBOR -> SQL/checkpoint -> restarted child -> populated REST passed (%s; opens=%d, closed=%d); synthetic fixture only", kind, s.Opened, s.Closed)
		})
	}
}

func nativeProjectionSnapshot(t *testing.T, ctx context.Context, db *store.DB) []byte {
	t.Helper()
	var b []byte
	err := db.Pool.QueryRow(ctx, `SELECT jsonb_build_object('cursor',(SELECT to_jsonb(c) FROM chain_history_cursor c WHERE chain='cardano'),'assets',(SELECT jsonb_agg(to_jsonb(a) ORDER BY unit) FROM assets a),'supply',(SELECT jsonb_agg(to_jsonb(a) ORDER BY unit) FROM chain_history_assets a),'transactions',(SELECT jsonb_agg(to_jsonb(a) ORDER BY transaction_id) FROM chain_history_transactions a),'records',(SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM evidence_archive_records a),'outbox',(SELECT jsonb_agg(to_jsonb(a) ORDER BY record_id) FROM evidence_archive_outbox a),'outputs',(SELECT jsonb_agg(to_jsonb(a) ORDER BY outref) FROM chain_history_outputs a),'datums',(SELECT jsonb_agg(to_jsonb(a) ORDER BY hash) FROM chain_history_datums a),'observations',(SELECT jsonb_agg(to_jsonb(a) ORDER BY record_id,observation_sha256) FROM evidence_archive_observations a),'blocks',(SELECT jsonb_agg(to_jsonb(a) ORDER BY chain) FROM block_cursors a),'collections',(SELECT jsonb_agg(to_jsonb(a) ORDER BY policy_id) FROM collections a))`).Scan(&b)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func unitForNativeFixture() string { return strings.Repeat("ee", 28) + "41" }

func verifyNativeProjection(t *testing.T, ctx context.Context, db *store.DB, b indexer.Block, expected store.Document, unit string, originals bool) {
	t.Helper()
	var height, slot, covered int64
	var hash, supply, burn string
	var txs, records, outbox int
	err := db.Pool.QueryRow(ctx, `SELECT height,slot,covered_slot,block_hash,(SELECT quantity::text FROM chain_history_assets WHERE unit=$1),(SELECT quantity::text FROM chain_history_assets WHERE unit=$2),(SELECT count(*) FROM chain_history_transactions),(SELECT count(*) FROM evidence_archive_records),(SELECT count(*) FROM evidence_archive_outbox) FROM chain_history_cursor WHERE chain='cardano'`, unit, unit[:56]+"42").Scan(&height, &slot, &covered, &hash, &supply, &burn, &txs, &records, &outbox)
	wantRecords := 0
	if originals {
		wantRecords = 3
	}
	if err != nil || height != b.Height || slot != b.Slot || covered != b.Slot || hash != b.Hash || supply != "7" || burn != "1" || txs != 1 || records != wantRecords || outbox != wantRecords {
		t.Fatal("checkpoint/supply/outbox mismatch", err, height, slot, covered, hash, supply, burn, txs, records, outbox)
	}
	txid := store.String(expected, "id")
	var fee string
	var ordinal int
	var refs, signers []byte
	if err = db.Pool.QueryRow(ctx, `SELECT transaction_fee,transaction_index,reference_inputs,required_extra_signatories FROM chain_history_transactions WHERE transaction_id=$1`, txid).Scan(&fee, &ordinal, &refs, &signers); err != nil || fee != "18446744073709551615" || ordinal != 0 || len(refs) == 0 || len(signers) == 0 || string(refs) == "null" || string(signers) == "null" {
		t.Fatal("exact fee/ordinal/known evidence lost", err, fee, ordinal)
	}
	var gotRefs []cardano.Ref
	var gotSigners []string
	wantRefs := []cardano.Ref{}
	for _, item := range expected["references"].([]any) {
		r := item.(store.Document)
		wantRefs = append(wantRefs, cardano.Ref{TxHash: store.String(r["transaction"].(store.Document), "id"), Index: uint32(store.Number(r, "index"))})
	}
	wantSigners := []string{}
	for _, signer := range expected["requiredExtraSignatories"].([]any) {
		wantSigners = append(wantSigners, signer.(string))
	}
	if json.Unmarshal(refs, &gotRefs) != nil || json.Unmarshal(signers, &gotSigners) != nil || !reflect.DeepEqual(gotRefs, wantRefs) || !reflect.DeepEqual(gotSigners, wantSigners) {
		t.Fatal("exact reference identities/indices or required signer set changed")
	}
	var match provider.Match
	if err = db.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, txid+"#0").Scan(&match); err != nil {
		t.Fatal(err)
	}
	out := expected["outputs"].([]any)[0].(store.Document)
	if match.Address != store.String(out, "address") || match.UTxO().Lovelace != "9007199254740993" || match.UTxO().Quantity(unit).String() != "9007199254740993" || match.Created == nil || match.Created.Slot != b.Slot || match.Created.Hash != b.Hash || match.DatumHash != store.String(out, "datumHash") || match.Datum != "d8799f1801ff" {
		t.Fatal("owner/economics/provenance changed")
	}
	if !originals {
		return
	}
	parts := b.OriginalEvidence[txid]
	if len(parts) != 3 {
		t.Fatal("fixture must retain body, witnesses and auxiliary data")
	}
	for _, want := range parts {
		var got evidence.Payload
		var raw, meta []byte
		var sourceHash string
		var sourceSlot int64
		if err = db.Pool.QueryRow(ctx, `SELECT hot_payload,metadata,metadata->'provenance'->>'blockHash',(context->>'blockSlot')::bigint FROM evidence_archive_records WHERE network='mainnet' AND kind=$1 AND hash=$2`, string(want.Key.Kind), want.Key.Hash).Scan(&raw, &meta, &sourceHash, &sourceSlot); err != nil {
			t.Fatal(err)
		}
		if json.Unmarshal(meta, &got) != nil {
			t.Fatal("invalid original metadata")
		}
		got.CBOR = raw
		if got.Verify() != nil || !bytes.Equal(raw, want.CBOR) || got.SHA256 != want.SHA256 || got.Provenance.Source != "adder-utxorpc" || got.Provenance.BlockHash != b.Hash || got.Provenance.TransactionIndex == nil || *got.Provenance.TransactionIndex != 0 || sourceHash != b.Hash || sourceSlot != b.Slot {
			t.Fatal("native original evidence/provenance differs:", want.Key.Kind)
		}
	}
}

func verifyNativeREST(t *testing.T, db *store.DB, e *indexer.Engine, c config.Config, unit string, slot int64) {
	t.Helper()
	h := (&api.Server{DB: db, Engine: e, Provider: e.Provider, Config: c}).Handler()
	get := func(path string) map[string]any {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Cache-Control", "no-store")
		h.ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("REST response", path, w.Code, w.Body.String())
		}
		d := json.NewDecoder(w.Body)
		d.UseNumber()
		var body map[string]any
		if d.Decode(&body) != nil {
			t.Fatal("REST JSON", path)
		}
		return body
	}
	page := get("/assets/cardano/" + unit)
	resolved, ok := page["resolved"].(map[string]any)
	if !ok || resolved["listed"] != false {
		t.Fatal("synthetic catalogue was presented as a live listing", page)
	}
	listing, ok := resolved["listing"].(map[string]any)
	if !ok {
		t.Fatal("missing resolved catalogue listing")
	}
	asset, ok := listing["asset"].(map[string]any)
	if !ok || asset["unit"] != unit || asset["policyId"] != unit[:56] || asset["assetName"] != "41" || asset["quantity"] != "7" || listing["name"] != "native-evidence" || listing["priceLovelace"] != "0" {
		t.Fatal("populated REST asset identity/economics differ", page)
	}
	// The batch route resolves the same SQL asset without upstream enrichment.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/assets/batch", strings.NewReader(string(store.JSON(store.Document{"assets": []store.Document{{"chain": "cardano", "unit": unit}}})))))
	if w.Code != 200 {
		t.Fatal("asset batch REST", w.Code, w.Body.String())
	}
	var batch struct {
		Listings []map[string]any `json:"listings"`
	}
	d := json.NewDecoder(w.Body)
	d.UseNumber()
	if d.Decode(&batch) != nil || len(batch.Listings) != 1 || !reflect.DeepEqual(batch.Listings[0], listing) {
		t.Fatal("batch REST projection mismatch", batch)
	}
	var sourceSlot int64
	if err := db.Pool.QueryRow(context.Background(), `SELECT created_at_slot FROM assets WHERE unit=$1`, unit).Scan(&sourceSlot); err != nil || sourceSlot != slot {
		t.Fatal("SQL asset provenance mismatch", err, sourceSlot)
	}

	collection := get("/collections/cardano/" + unit[:56])
	if collection["policyId"] != unit[:56] || collection["assetsComplete"] != false || collection["nftCount"] != json.Number("1") || collection["assetCount"] != json.Number("2") || collection["volumeLovelace"] != "0" {
		t.Fatal("partial fixture incorrectly claims complete catalogue", collection)
	}
}
