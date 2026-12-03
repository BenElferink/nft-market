package api

// Test-only fee responder for browser/public-handler compatibility. This is not
// a private authorizer, cryptographic login, SQL loyalty or ledger fixture.
import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/feeauthorizer"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const readonlyPolicy = "8804474d85430846883b804375b26b17c563df2338ea9b46652c3164"

type readonlyWalletFixture struct {
	mu           sync.Mutex
	mode         string
	reads        []store.Document
	blocked      int
	blockedPaths []string
	active       int
}

func newReadonlyWalletFixture() *readonlyWalletFixture {
	return &readonlyWalletFixture{mode: "base", reads: []store.Document{}}
}
func (f *readonlyWalletFixture) control(w http.ResponseWriter, r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/__fixture/readonly") {
		if r.URL.Path != "/__fixture/readonly" {
			respond(w, 404, store.Document{"error": "unknown fixture path"})
			return true
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodPost {
			var b struct {
				Mode string `json:"mode"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
			dec.DisallowUnknownFields()
			if dec.Decode(&b) != nil {
				respond(w, 400, store.Document{"error": "invalid fixture mode"})
				return true
			}
			switch b.Mode {
			case "base", "holder", "suspended", "unavailable", "invalid", "delayed":
			default:
				respond(w, 400, store.Document{"error": "invalid fixture mode"})
				return true
			}
			f.mode = b.Mode
			f.reads = []store.Document{}
		} else if r.Method != http.MethodGet {
			respond(w, 405, store.Document{"error": "method"})
			return true
		}
		respond(w, 200, store.Document{"mode": f.mode, "reads": f.reads, "blocked": f.blocked, "blockedPaths": f.blockedPaths, "active": f.active, "syntheticSession": true, "cryptographicLoginVerified": false})
		return true
	}
	if (r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions && !(r.Method == http.MethodPost && (r.URL.Path == "/loyalty/summary" || r.URL.Path == "/collections/batch" || r.URL.Path == "/assets/batch"))) || strings.HasPrefix(r.URL.Path, "/transactions/") || strings.HasPrefix(r.URL.Path, "/registry/") || strings.HasPrefix(r.URL.Path, "/chain/") || strings.HasPrefix(r.URL.Path, "/loyalty/") && r.URL.Path != "/loyalty/summary" {
		f.mu.Lock()
		f.blocked++
		f.blockedPaths = append(f.blockedPaths, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		respond(w, 403, store.Document{"error": "Signing and transaction paths are forbidden in read-only QA."})
		return true
	}
	return false
}
func (f *readonlyWalletFixture) Call(ctx context.Context, path string, body any) (json.RawMessage, error) {
	if path != "/loyalty/summary" {
		return nil, fmt.Errorf("unexpected read-only fee operation")
	}
	raw, e := json.Marshal(body)
	if e != nil {
		return nil, e
	}
	var b struct {
		Wallet       loyalty.Wallet `json:"wallet"`
		SessionToken string         `json:"sessionToken"`
	}
	if e = json.Unmarshal(raw, &b); e != nil {
		return nil, e
	}
	f.mu.Lock()
	mode := f.mode
	f.active++
	defer func() { f.mu.Lock(); f.active--; f.mu.Unlock() }()
	if len(f.reads) >= 128 {
		f.mu.Unlock()
		return nil, fmt.Errorf("fixture read bound")
	}
	f.reads = append(f.reads, store.Document{"address": b.Wallet.ChangeAddress, "stakeAddress": b.Wallet.StakeAddress, "sessionTokenPresent": b.SessionToken != "", "wallet": b.Wallet})
	f.mu.Unlock()
	if mode == "delayed" {
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if mode == "unavailable" {
		return nil, fmt.Errorf("PRIVATE_FIXTURE_CANARY must not reach browser")
	}
	if mode == "invalid" || b.SessionToken != "" {
		return nil, &feeauthorizer.RemoteError{Status: 400, Message: "Synthetic session expired; verify wallet ownership again."}
	}
	primary, _ := cardano.FromKeys(strings.Repeat("12", 28), strings.Repeat("34", 28), "mainnet")
	payment, _ := cardano.FromKeys(strings.Repeat("12", 28), "", "mainnet")
	verified := mode != "base" && (b.Wallet.ChangeAddress == primary || b.Wallet.ChangeAddress == payment)
	count := 0
	if verified {
		count = 199
	}
	tier := count / 100
	eligible := verified && b.Wallet.StakeAddress != nil && *b.Wallet.StakeAddress != "" && !b.Wallet.HolderOptOut && mode != "suspended"
	discount := 0
	eligibility := "unverified"
	categories := []string{}
	if eligible {
		discount = 1
		eligibility = "eligible"
		categories = []string{"bad-fox-3d"}
	}
	if b.Wallet.HolderOptOut {
		eligibility = "opted-out"
	}
	health := "healthy"
	if mode == "suspended" {
		health = "suspended"
		eligibility = "unavailable"
	}
	tiers := []store.Document{}
	for i := 0; i < 4; i++ {
		tiers = append(tiers, store.Document{"tier": i, "minimumConfirmedCount": i * 100, "singleLovelace": fmt.Sprint((5 - i - discount) * 1000000), "batchLovelace": fmt.Sprint((25 - i*5 - discount*5) * 1000000)})
	}
	return json.Marshal(store.Document{"network": "mainnet", "programId": "synthetic-readonly-fixture", "identityVerified": verified, "confirmedCount": count, "pendingCount": 2, "tier": tier, "currentFeeLovelace": tiers[tier]["singleLovelace"], "currentBatchFeeLovelace": tiers[tier]["batchLovelace"], "nextTier": tier + 1, "nextFeeLovelace": tiers[tier+1]["singleLovelace"], "nextBatchFeeLovelace": tiers[tier+1]["batchLovelace"], "remainingToNextTier": 100 - count%100, "health": health, "stableThroughSlot": "1000000", "stableThroughHash": strings.Repeat("a", 64), "tiers": tiers, "holderEligibility": eligibility, "holderCategories": categories, "holderEvidence": []any{}, "benefitCategories": []store.Document{{"id": "bad-fox-3d", "policyId": readonlyPolicy, "title": "Bad Fox 3D", "eligibility": eligibility, "listingAvailability": "unavailable"}}})
}
func TestReadonlyWalletFixtureBoundaries(t *testing.T) {
	f := newReadonlyWalletFixture()
	if _, e := f.Call(context.Background(), "/loyalty/verify", nil); e == nil {
		t.Fatal("proof operation admitted")
	}

}

func TestReadonlyWalletFixtureRejectsMutationAndUnknownScenarios(t *testing.T) {
	f := newReadonlyWalletFixture()
	for _, path := range []string{"/transactions/submit", "/registry/submit", "/chain/evaluate", "/loyalty/challenge", "/loyalty/verify", "/loyalty/quote", "/loyalty/holder/verify"} {
		w := httptest.NewRecorder()
		if !f.control(w, httptest.NewRequest("POST", path, strings.NewReader("{}"))) || w.Code != 403 {
			t.Fatalf("unsafe path admitted %s", path)
		}
	}
	w := httptest.NewRecorder()
	f.control(w, httptest.NewRequest("POST", "/__fixture/readonly", strings.NewReader(`{"mode":"anything"}`)))
	if w.Code != 400 || f.mode != "base" {
		t.Fatal("unknown scenario mutated fixture")
	}
}
func TestReadonlyWalletFixtureIdentityAndCancellation(t *testing.T) {
	f := newReadonlyWalletFixture()
	f.mode = "holder"
	primary, _ := cardano.FromKeys(strings.Repeat("12", 28), strings.Repeat("34", 28), "mainnet")
	stake := cardano.Stake(primary)
	body := map[string]any{"wallet": loyalty.Wallet{ChangeAddress: primary, StakeAddress: &stake}}
	raw, e := f.Call(context.Background(), "/loyalty/summary", body)
	if e != nil {
		t.Fatal(e)
	}
	var v store.Document
	json.Unmarshal(raw, &v)
	if v["holderEligibility"] != "eligible" || v["currentFeeLovelace"] != "3000000" {
		t.Fatalf("wrong synthetic holder summary %s", raw)
	}
	f.mode = "delayed"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = f.Call(ctx, "/loyalty/summary", body); e != context.Canceled {
		t.Fatalf("cancellation lost: %v", e)
	}
	if f.active != 0 {
		t.Fatal("active request leaked")
	}
}
