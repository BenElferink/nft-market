package releaserehearsal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/registry"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func responseClient(body string) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
}

func TestSQLPendingExitAndMutationNeverReplays(t *testing.T) {
	out := receipt("sql-disconnected", "not-ready")
	out.Checks = []Check{{"worker-reconnected-or-journaled-replacement-ready", false}}
	body, _ := json.Marshal(out)
	var printed bytes.Buffer
	if code := remoteUsingClient(context.Background(), &printed, "GET", "/check/sql-disconnected", "sql-disconnected", responseClient(string(body))); code != 2 {
		t.Fatal("expected pending exit2", code, printed.String())
	}
	var calls int
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("PRIVATE_SENTINEL") })}
	printed.Reset()
	if code := remoteUsingClient(context.Background(), &printed, "POST", "/disconnect-sql", "disconnect-sql", client); code != 1 || calls != 1 || strings.Contains(printed.String(), "PRIVATE_SENTINEL") {
		t.Fatal("uncertain mutation replayed or raw error escaped", code, calls, printed.String())
	}
}

func TestControlReceiptsRejectUnknownClaimsAndSensitiveText(t *testing.T) {
	good := receipt("ready", "none")
	good.Passed = true
	good.Checks = []Check{{"exact-fresh-baseline", true}}
	good.Facts.BaselineIdentity = "aggro-render-v1"
	if !validReceipt(good, "ready") {
		t.Fatal("bounded receipt rejected")
	}
	for name, mutate := range map[string]func(*Receipt){
		"native claim": func(r *Receipt) { r.NativeQualified = true }, "billing claim": func(r *Receipt) { r.BillingKnown = true }, "cutover claim": func(r *Receipt) { r.CutoverAuthorized = true },
		"raw error": func(r *Receipt) { r.Code = "PRIVATE_SENTINEL" }, "raw owner": func(r *Receipt) { r.Facts.SourceOwnerSHA256 = "PRIVATE_SENTINEL" },
		"arbitrary state": func(r *Receipt) { r.Facts.RecoveryState = "PRIVATE_SENTINEL" }, "contradictory passed": func(r *Receipt) { r.Checks[0].Passed = false },
	} {
		t.Run(name, func(t *testing.T) {
			copy := good
			copy.Checks = append([]Check(nil), good.Checks...)
			mutate(&copy)
			if validReceipt(copy, "ready") {
				t.Fatal("untrusted receipt accepted")
			}
		})
	}
	body, _ := json.Marshal(good)
	for _, raw := range []string{string(body[:len(body)-1]) + `,"privateRaw":"PRIVATE_SENTINEL"}`, string(body) + `{}`, strings.Repeat("x", maxReceipt+1)} {
		got := readControl(context.Background(), responseClient(raw), "GET", "/check/ready", "ready")
		encoded, _ := json.Marshal(got)
		if got.Passed || got.Code != "invalid-control-receipt" && got.Code != "control-unavailable" || bytes.Contains(encoded, []byte("PRIVATE_SENTINEL")) {
			t.Fatal("unsafe server response accepted or reflected", string(encoded))
		}
	}
}

func TestSyntheticPeerExactKupoAndMintProtocol(t *testing.T) {
	peer := newPeer()
	r := httptest.NewRequest("GET", "http://"+providerAddress+"/checkpoints", nil)
	w := httptest.NewRecorder()
	peer.ServeHTTP(w, r)
	var points []provider.Point
	if json.Unmarshal(w.Body.Bytes(), &points) != nil || len(points) != 1 || points[0].Slot != fixtureSlot || points[0].Hash != initialHash {
		t.Fatal("Kupo identity shape differs", w.Body.String())
	}
	point := fixtureSlot
	request := rpcRequest{Method: "findIntersection", Params: json.RawMessage(`{"points":[{"slot":100000000,"id":"` + initialHash + `"}]}`)}
	if _, ok := rpcAnswer(request, &point); !ok {
		t.Fatal("exact original checkpoint rejected")
	}
	answer, ok := rpcAnswer(rpcRequest{Method: "nextBlock"}, &point)
	encoded, _ := json.Marshal(answer)
	if !ok || point != fixtureSlot+1 || !bytes.Contains(encoded, []byte(`"height":2`)) || !bytes.Contains(encoded, []byte(`"01":"1"`)) || bytes.Contains(encoded, []byte("cbor")) {
		t.Fatal("mint fixture changed or fabricated CBOR", string(encoded))
	}
	request.Params = json.RawMessage(`{"points":[{"slot":100000000,"id":"` + mintedHash + `"}]}`)
	if _, ok = rpcAnswer(request, &point); ok {
		t.Fatal("wrong checkpoint hash accepted")
	}
	for _, method := range []string{"submitTransaction", "evaluateTransaction", "queryLedgerState/utxo", "PRIVATE_SENTINEL"} {
		if _, ok = rpcAnswer(rpcRequest{Method: method}, &point); ok {
			t.Fatal("unsupported signing/provider request accepted", method)
		}
	}
}

func TestSyntheticFailureArmsAndExecutesExactlyOnceUnderRace(t *testing.T) {
	peer := newPeer()
	var armed atomic.Int32
	var group sync.WaitGroup
	for n := 0; n < 40; n++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if peer.armOnce() {
				armed.Add(1)
			}
		}()
	}
	group.Wait()
	if armed.Load() != 1 {
		t.Fatal("multiple fault arms", armed.Load())
	}
	r := httptest.NewRequest("GET", "http://"+providerAddress+"/", nil)
	r.Header.Set("Upgrade", "websocket")
	w := httptest.NewRecorder()
	peer.ServeHTTP(w, r)
	if w.Code != 503 || peer.injected.Load() != 1 || peer.armed.Load() || peer.armOnce() {
		t.Fatal("one-shot upgrade failure not consumed exactly once")
	}
	if peer.active.Load() != 0 || peer.peak.Load() != 0 {
		t.Fatal("rejected upgrade counted as established session")
	}
}

func TestInitialLatencyGateRequiresReadySignalAndNewTurnOnce(t *testing.T) {
	peer := newPeer()
	if peer.shouldGate(0) {
		t.Fatal("latency introduced before actual readiness observation")
	}
	peer.gatePermitted.Store(true)
	if peer.shouldGate(1) {
		t.Fatal("late request gated an expiring native turn")
	}
	if !peer.shouldGate(0) || peer.shouldGate(0) {
		t.Fatal("exactly one new turn must be gated")
	}
	peer.occupied.Store(true)
	r := httptest.NewRequest("GET", "http://"+providerAddress+"/", nil)
	r.Header.Set("Upgrade", "websocket")
	w := httptest.NewRecorder()
	peer.ServeHTTP(w, r)
	if w.Code != 429 || peer.active.Load() != 0 || peer.overlapRejections.Load() != 1 {
		t.Fatal("synthetic upstream single-session limit not enforced")
	}
}

func TestAnonymousConsoleAccessCannotBecomeAuthenticatedProof(t *testing.T) {
	c := &controller{client: responseClient(`{"schemaVersion":1,"platform":"render","readOnly":true,"sources":{}}`)}
	_, authenticated, actual, _, _, _ := c.consoleChecks(context.Background())
	if authenticated || actual || c.cookie != nil {
		t.Fatal("anonymous runtime response bypassed actual login proof")
	}
}

func TestWatchHashIncludesExactEmbeddedVenueIdentity(t *testing.T) {
	actual, err := fixtureWatchHash(registry.Venues)
	if err != nil || !hex64(actual) || actual == digest("historical-references-and-body-signers-v2\nmainnet") {
		t.Fatal("worker image venue identity missing", err)
	}
	first := []byte(`[{"venue":"b","address":"2"},{"venue":"a","address":"1"}]`)
	second := []byte(`[{"venue":"a","address":"1"},{"venue":"b","address":"2"}]`)
	a, _ := fixtureWatchHash(first)
	b, _ := fixtureWatchHash(second)
	if a != b || a != digest("a:1\nb:2\nhistorical-references-and-body-signers-v2\nmainnet") {
		t.Fatal("worker watch hash order/version differs")
	}
	for _, raw := range [][]byte{nil, []byte(`[]`), []byte(`[{"venue":"a"}]`)} {
		if _, err = fixtureWatchHash(raw); err == nil {
			t.Fatal("incomplete embedded identity became empty proof")
		}
	}
}

func TestPhaseDeadlinesFitRunnerAndWholeLifetime(t *testing.T) {
	if serveLimit != 420*time.Second || phaseLimit("sql-disconnected") > 3*time.Second || phaseLimit("restarted") >= 220*time.Second || phaseLimit("initial") >= 90*time.Second || phaseLimit("failed") >= 150*time.Second {
		t.Fatal("phase bounds exceed owned runner")
	}
}
