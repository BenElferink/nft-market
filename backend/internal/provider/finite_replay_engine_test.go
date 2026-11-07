package provider_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/coder/websocket"
)

var finiteAnchor = provider.Point{Slot: 23068793, Hash: "69c44ac1dda2ec74646e4223bc804d9126f719b1c245dadc2ad65e8de1b276d7"}
var finiteMary = provider.Point{Slot: 23068800, Hash: "a650a3f398ba4a9427ec8c293e9f7156d81fd2f7ca849014d8d2c1156c359b3a"}

const finiteAnchorHeight int64 = 5406746
const finiteMaryRawSHA = "27c0a0ee543690d2037a24e447fedd725933dd7f7a0caa2c67eeaf15c6b8aa85"

type finiteInput struct {
	Permit    provider.FiniteReplayPermitForTest `json:"permit"`
	UTxOKey   string                             `json:"utxoKey"`
	OgmiosKey string                             `json:"ogmiosKey"`
}
type finiteState struct {
	Genesis, Opened, Closed int
	Points                  []struct {
		Slot int64  `json:"slot"`
		Hash string `json:"hash"`
	}
	Next, AfterNext struct {
		Slot int64  `json:"slot"`
		Hash string `json:"hash"`
	}
}

func finitePeer(t *testing.T) (string, func() finiteState) {
	t.Helper()
	path := os.Getenv("NATIVE_ADDER_FIXTURE_PEER")
	raw, err := os.ReadFile("../indexer/testdata/native/captured/mary-apply.cbor")
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != "ef369bf1e9bc571e8ce9a1507a792d20da49fc2a09ca0c6bd9ce18e1e01dbc14" {
		t.Fatal("captured Mary fixture mismatch")
	}
	input, _ := json.Marshal(map[string]any{"native": raw, "mode": "finite-progress", "previousSlot": finiteAnchor.Slot})
	cmd := exec.Command(path)
	cmd.Env = []string{"LANG=C"}
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		t.Fatal("fixture start")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			t.Error("fixture hard cleanup")
		}
	})
	ready := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(io.LimitReader(stdout, 4096))
		var v struct{ URL string }
		if s.Scan() && json.Unmarshal(s.Bytes(), &v) == nil {
			ready <- v.URL
		} else {
			ready <- ""
		}
	}()
	var endpoint string
	select {
	case endpoint = <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("fixture readiness")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Path != "" || u.RawQuery != "" || u.User != nil {
		t.Fatal("fixture endpoint")
	}
	return endpoint, func() finiteState {
		t.Helper()
		c := &http.Client{Timeout: 2 * time.Second}
		r, err := c.Get(endpoint + "/fixture-state")
		if err != nil {
			t.Fatal("fixture state")
		}
		defer r.Body.Close()
		var s finiteState
		if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&s) != nil {
			t.Fatal("fixture state shape")
		}
		return s
	}
}
func finiteProof(t *testing.T, s finiteState) string {
	next := provider.Point{Slot: s.Next.Slot, Hash: s.Next.Hash}
	after := provider.Point{Slot: s.AfterNext.Slot, Hash: s.AfterNext.Hash}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			_, raw, err := c.Read(r.Context())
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
				t.Error("proof request")
				return
			}
			var result any
			switch q.Method {
			case "queryNetwork/genesisConfiguration":
				result = store.Document{"networkMagic": 764824073}
			case "findIntersection":
				if len(q.Params.Points) != 1 {
					t.Error("proof points")
					return
				}
				p := provider.Point{Slot: q.Params.Points[0].Slot, Hash: q.Params.Points[0].ID}
				if p != finiteAnchor && p != finiteMary && p != next && p != after {
					t.Error("unexpected proof point")
					return
				}
				cutoff := finiteMary.Slot
				if p == after {
					cutoff = next.Slot
				}
				result = store.Document{"intersection": store.Document{"slot": p.Slot, "id": p.Hash}, "tip": store.Document{"slot": cutoff + indexer.StabilitySlots, "id": strings.Repeat("d", 64)}}
			default:
				t.Error("forbidden fallback/proof method")
				return
			}
			if c.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q.ID, "result": result})) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}
func finitePermit(native bool) provider.FiniteReplayPermitForTest {
	return provider.FiniteReplayPermitForTest{Scope: provider.FiniteReplayScopeForTest, Native: native, ExpiresAt: time.Now().Add(5 * time.Minute), UTxOResource: provider.FiniteUTxOResourceForTest, OgmiosResource: provider.FiniteOgmiosResourceForTest}
}
func TestFiniteReplayDiagnosticLocal(t *testing.T) {
	if os.Getenv("NFT203_FINITE_LOCAL") != "yes" {
		t.Skip("explicit local finite replay runner required")
	}
	endpoint, state := finitePeer(t)
	proof := finiteProof(t, state())
	runFiniteReplay(t, finiteInput{Permit: finitePermit(false)}, endpoint, proof)
	s := state()
	if s.Genesis != 2 || s.Opened != 2 || s.Closed != 2 || len(s.Points) != 2 || s.Points[0].Hash != finiteAnchor.Hash || s.Points[1].Hash != finiteMary.Hash {
		t.Fatal("fixture exact streams/resume/closure")
	}
}
func TestFiniteReplayDiagnosticNative(t *testing.T) {
	if os.Getenv("NFT203_FINITE_NATIVE") != "yes" {
		t.Skip("explicit reviewed permit and native finite replay runner required")
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 32769))
	if err != nil || len(raw) > 32768 {
		t.Fatal("native input bound")
	}
	var in finiteInput
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF || !in.Permit.Native {
		t.Fatal("native input shape")
	}
	for _, key := range []string{in.UTxOKey, in.OgmiosKey} {
		if len(key) < 1 || len(key) > 8192 {
			t.Fatal("credential shape")
		}
		for _, c := range key {
			if c <= 32 || c >= 127 {
				t.Fatal("credential shape")
			}
		}
	}
	runFiniteReplay(t, in, "https://cardano-mainnet.utxorpc-m1.demeter.run", "wss://cardano-mainnet-v7.ogmios-m1.dmtr.host")
}
func runFiniteReplay(t *testing.T, in finiteInput, utxo, ogmios string) {
	t.Helper()
	if os.Getenv("TEST_DATABASE_URL") == "" || !filepath.IsAbs(os.Getenv("NATIVE_ADDER_BINARY")) {
		t.Fatal("disposable SQL and exact executable required")
	}
	output := os.Getenv("FINITE_REPLAY_OUTPUT")
	if output != "/qualification-output" {
		t.Fatal("fixed output mount required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	db := &store.DB{Pool: testdb.Open(t)}
	guard, err := provider.NewFiniteReplayGuardForTest(ctx, in.Permit)
	if err != nil {
		t.Fatal("finite permit refused")
	}
	cfg := config.Config{HistorySource: "adder", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, UTxORPCURL: utxo, UTxORPCKey: in.UTxOKey, UTxORPCKeyHeader: "dmtr-api-key", OgmiosURL: ogmios, OgmiosKey: in.OgmiosKey, AdderBridgePath: os.Getenv("NATIVE_ADDER_BINARY"), ProviderAdmission: config.ProviderAdmission{Required: true, SessionHold: 8 * time.Second, QueueWait: 3 * time.Second}}
	if cfg.UTxORPCOriginalCBOR || cfg.UTxORPCMeteringVerified || config.ValidateChainSource(&cfg) == nil {
		t.Fatal("production qualification gate changed")
	}
	// The production watch hash is computed from the unchanged network/retention
	// identifier and empty diagnostic watch set; no fictional assets are seeded.
	watch := sha256.Sum256([]byte("historical-references-and-body-signers-v2\nmainnet"))
	if _, err = db.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at)VALUES('cardano',$1,$2,$3,$4,$2,$5);`, finiteAnchorHeight, finiteAnchor.Slot, finiteAnchor.Hash, hex.EncodeToString(watch[:]), time.Now().UnixMilli()); err != nil {
		t.Fatal("disposable anchor seed")
	}
	if _, err = db.Pool.Exec(ctx, `INSERT INTO block_cursors(chain,height,slot,block_hash,updated_at)VALUES('cardano',$1,$2,$3,$4)`, finiteAnchorHeight, finiteAnchor.Slot, finiteAnchor.Hash, time.Now().UnixMilli()); err != nil {
		t.Fatal("disposable anchor mirror")
	}
	var checkpoints []provider.Point
	var firstRecords map[string]string
	complete := false
	phase := "first-turn"
	defer func() {
		if complete {
			return
		}
		partial := map[string]any{"accepted": false, "nativeProvider": in.Permit.Native, "phase": phase, "stats": guard.Stats(), "completedCheckpoints": checkpoints, "qualificationFlagsFalse": !cfg.UTxORPCOriginalCBOR && !cfg.UTxORPCMeteringVerified, "rawErrorsRetained": false, "stopCriterion": "test-only-two-originals-per-turn"}
		raw, _ := json.MarshalIndent(partial, "", "  ")
		f, err := os.OpenFile(filepath.Join(output, "partial-observation.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_, _ = f.Write(raw)
			_ = f.Close()
		}
	}()
	// These refuse before any request even in the explicitly admitted test path.
	for _, change := range []func(*config.Config){func(c *config.Config) { c.UTxORPCMeteringVerified = true }, func(c *config.Config) { c.UTxORPCOriginalCBOR = true }, func(c *config.Config) { c.UTxORPCURL = "https://foreign.example" }, func(c *config.Config) { c.ProviderAdmission.Required = false }} {
		bad := cfg
		change(&bad)
		if _, err := guard.Source(provider.New(bad), db); err == nil {
			t.Fatal("diagnostic source admitted invalid configuration")
		}
	}

	for turn := 0; turn < 2; turn++ {
		if turn == 1 {
			phase = "second-turn"
		}
		client := provider.New(cfg)
		source, err := guard.Source(client, db)
		if err != nil {
			t.Fatal("diagnostic admission")
		}
		engine := &indexer.Engine{DB: db, Queue: queue.Queue{DB: db}, Provider: client, ChainSource: source}
		t.Cleanup(engine.Close)
		if _, err = queue.Enqueue(ctx, db.Pool, "qa-finite-replay", indexer.Work{Kind: "chain-discover"}, "", 0); err != nil {
			t.Fatal("disposable job enqueue")
		}
		job, err := engine.Queue.Claim(ctx, "qa-finite-replay")
		if err != nil || job == nil {
			t.Fatal("disposable job claim")
		}
		err = engine.Process(ctx, job)
		engine.Close()
		if err != nil {
			t.Fatal("finite turn failed; no retry, raw details suppressed")
		}
		var height int64
		var cp provider.Point
		if db.Pool.QueryRow(ctx, `SELECT height,slot,block_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&height, &cp.Slot, &cp.Hash) != nil {
			t.Fatal("checkpoint read")
		}
		prior := finiteAnchor
		if turn > 0 {
			prior = checkpoints[turn-1]
		}
		if cp.Slot <= prior.Slot || cp.Hash == prior.Hash || height <= finiteAnchorHeight {
			t.Fatal("bounded coverage gap: no further ordinary progress")
		}
		checkpoints = append(checkpoints, cp)
		records := finiteRecords(t, ctx, db)
		if turn == 0 {
			firstRecords = records
		} else {
			for id, row := range firstRecords {
				if records[id] != row {
					t.Fatal("prior original record changed after restart")
				}
			}
		}
		finiteVerifyOriginals(t, ctx, db, guard.Originals(), height)
	}
	stats := guard.Stats()
	if stats.Turns != 2 || stats.UTxOCalls != 4 || stats.OgmiosCalls != 8 || stats.Upgrades != 4 || len(stats.Opens) != 2 || stats.Opens[0] != finiteAnchor || stats.Opens[1] != checkpoints[0] || !reflect.DeepEqual(stats.Acknowledged, checkpoints) {
		t.Fatal("exact pre-dispatch counters/SQL-before-ACK/restart proof")
	}
	originals := guard.Originals()
	knownMary := false
	manifest := make([]map[string]any, 0, len(originals))
	for i, b := range originals {
		raw := b.Original.CBOR
		digest := fmt.Sprintf("%x", sha256.Sum256(raw))
		if b.Point == finiteMary && b.Height == finiteAnchorHeight+1 && digest == finiteMaryRawSHA {
			knownMary = true
		}
		name := fmt.Sprintf("original-%05d.cbor", i)
		f, err := os.OpenFile(filepath.Join(output, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			t.Fatal("original output")
		}
		_, err = f.Write(raw)
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			t.Fatal("original output write")
		}
		manifest = append(manifest, map[string]any{"file": name, "sha256": digest, "bytes": len(raw), "height": b.Height, "point": b.Point})
	}
	if !knownMary {
		t.Fatal("known first Mary original not observed")
	}
	result := map[string]any{"accepted": true, "nativeProvider": in.Permit.Native, "stats": stats, "checkpoints": checkpoints, "originals": manifest, "qualificationFlagsFalse": !cfg.UTxORPCOriginalCBOR && !cfg.UTxORPCMeteringVerified, "sqlBeforeAck": true, "priorOriginalRecordsUnchanged": true, "fullHistoryVerified": false, "meteringVerified": false, "populatedNativeRESTVerified": false, "rpoRtoVerified": false, "stopCriterion": "test-only-two-originals-per-turn", "productionNaturalYieldVerified": false, "retainedOriginalRecords": len(finiteRecords(t, ctx, db))}
	raw, _ := json.MarshalIndent(result, "", "  ")
	f, err := os.OpenFile(filepath.Join(output, "observation.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal("observation output")
	}
	_, err = f.Write(raw)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatal("observation output write")
	}
	complete = true
	fmt.Println("FINITE_REPLAY_OK")
}
func finiteRecords(t *testing.T, ctx context.Context, db *store.DB) map[string]string {
	t.Helper()
	rows, err := db.Pool.Query(ctx, `SELECT id::text,jsonb_build_object('kind',kind,'hash',hash,'hot',encode(hot_payload,'hex'),'metadata',metadata)::text FROM evidence_archive_records ORDER BY id`)
	if err != nil {
		t.Fatal("original records read")
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, row string
		if rows.Scan(&id, &row) != nil {
			t.Fatal("original records scan")
		}
		out[id] = row
	}
	if rows.Err() != nil {
		t.Fatal("original records rows")
	}
	return out
}
func finiteVerifyOriginals(t *testing.T, ctx context.Context, db *store.DB, originals []provider.OriginalBlock, committedHeight int64) {
	t.Helper()
	for _, o := range originals {
		if o.Height > committedHeight {
			continue
		}
		b, err := indexer.DecodeOriginalBlock(o, "mainnet")
		if err != nil {
			t.Fatal("original decode")
		}
		for txID, parts := range b.OriginalEvidence {
			var retained bool
			if db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM chain_history_transactions WHERE transaction_id=$1)`, txID).Scan(&retained) != nil {
				t.Fatal("retained transaction lookup")
			}
			if !retained {
				continue
			}
			for _, want := range parts {
				var raw, meta []byte
				if db.Pool.QueryRow(ctx, `SELECT hot_payload,metadata FROM evidence_archive_records WHERE network='mainnet' AND kind=$1 AND hash=$2`, string(want.Key.Kind), want.Key.Hash).Scan(&raw, &meta) != nil {
					t.Fatal("committed original missing")
				}
				var got evidence.Payload
				if json.Unmarshal(meta, &got) != nil {
					t.Fatal("original metadata")
				}
				got.CBOR = raw
				if got.Verify() != nil || !bytes.Equal(raw, want.CBOR) || got.SHA256 != want.SHA256 || got.Provenance.Source != "adder-utxorpc" || got.Provenance.BlockHash != b.Hash {
					t.Fatal("committed original differs")
				}
			}
		}
	}
}
