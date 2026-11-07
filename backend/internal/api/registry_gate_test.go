package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/transactions"
)

func TestInitializedRegistryGateIsSharedByConfigOwnershipAndTransactions(t *testing.T) {
	for _, mode := range []string{"valid", "activation-off", "no-release", "no-root", "duplicate-root", "root-spent", "wrong-quantity", "wrong-address", "bad-thread", "hashed-root"} {
		t.Run(mode, func(t *testing.T) {
			db := integrationDB(t)
			f := newOwnershipFixture(t, db, true)
			f.server.Config.Activation.MarketIsLive = true
			f.seedCollection()
			configStatus, ownerStatus, transactionStatus := 200, 200, 400
			f.mu.Lock()
			switch mode {
			case "activation-off":
				f.server.Config.Activation.MarketIsLive = false
				transactionStatus = 503
			case "no-release":
				f.server.Config.Public.Release = nil
				ownerStatus = 503
				transactionStatus = 503
			case "no-root":
				f.rootMissing = true
				ownerStatus = 503
				transactionStatus = 503
			case "duplicate-root":
				f.rootDuplicate = true
				configStatus = 503
				ownerStatus = 503
				transactionStatus = 503
			case "root-spent":
				f.nodeRootSpent = true
				configStatus = 503
				ownerStatus = 503
				transactionStatus = 503
			case "wrong-quantity":
				f.nodeRootQuantity = "2"
				configStatus = 503
				ownerStatus = 503
				transactionStatus = 503
			case "wrong-address":
				f.nodeRootWrongAddress = true
				configStatus = 503
				ownerStatus = 503
				transactionStatus = 503
			case "bad-thread":
				f.nodeBadRootDatum = true
				configStatus = 503
				ownerStatus = 503
				transactionStatus = 503
			case "hashed-root":
				f.nodeHashOnlyRoot = true
				configStatus = 503
				ownerStatus = 503
				transactionStatus = 503
			}
			f.mu.Unlock()
			h := f.server.Handler()
			configResponse := httptest.NewRecorder()
			h.ServeHTTP(configResponse, httptest.NewRequest("GET", "https://api.aggro.pro/config", nil))
			if configResponse.Code != configStatus {
				t.Fatalf("config gate status=%d want=%d body=%s", configResponse.Code, configStatus, configResponse.Body.String())
			}
			if configStatus == 200 {
				var public config.Public
				if err := json.Unmarshal(configResponse.Body.Bytes(), &public); err != nil || public.TradingAvailable != (mode == "valid") {
					t.Fatalf("incorrect trading availability %+v error=%v", public, err)
				}
			}
			ownerResponse := httptest.NewRecorder()
			h.ServeHTTP(ownerResponse, httptest.NewRequest("GET", "https://api.aggro.pro/collections/cardano/"+f.policy+"?ownership=live", nil))
			if ownerResponse.Code != ownerStatus {
				t.Fatalf("owner gate status=%d want=%d body=%s", ownerResponse.Code, ownerStatus, ownerResponse.Body.String())
			}
			// A valid registry gate still needs independent stable fee accounting.
			// This fixture has no history engine, so no submission/evaluation occurs.
			if mode == "valid" {
				transactionStatus = 503
			}
			for _, operation := range []string{"validate", "submit"} {
				body := transactions.Request{CBOR: "00", Intent: transactions.Intent{Chain: "cardano"}}
				r := httptest.NewRequest("POST", "https://api.aggro.pro/transactions/"+operation, bytes.NewReader(store.JSON(body)))
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != transactionStatus {
					t.Errorf("%s gate status=%d want=%d body=%s", operation, w.Code, transactionStatus, w.Body.String())
				}
			}
		})
	}
}

func TestReferenceQueriesUseCurrentNodeAndNormalizeHashCase(t *testing.T) {
	for _, spent := range []bool{false, true} {
		t.Run(map[bool]string{false: "unspent", true: "spent"}[spent], func(t *testing.T) {
			db := integrationDB(t)
			f := newOwnershipFixture(t, db, true)
			f.mu.Lock()
			f.nodeSpent = spent
			f.mu.Unlock()
			body := store.Document{"refs": []cardano.Ref{{TxHash: strings.Repeat("F", 64), Index: 0}}}
			r := httptest.NewRequest("POST", "https://api.aggro.pro/chain/utxos", bytes.NewReader(store.JSON(body)))
			w := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(w, r)
			var rows []cardano.UTxO
			if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || w.Code != 200 {
				t.Fatalf("refs response status=%d body=%s error=%v", w.Code, w.Body.String(), err)
			}
			if spent {
				if len(rows) != 0 {
					t.Fatalf("spent Kupo candidate returned as current: %+v", rows)
				}
			} else if len(rows) != 1 || rows[0].TxHash != strings.Repeat("f", 64) || rows[0].DatumType != "inline" {
				t.Fatalf("node ref or case normalization incorrect: %+v", rows)
			}
		})
	}
}

func TestEmptyReferenceQueryReturnsEmptyWithoutProviders(t *testing.T) {
	s := Server{}
	value, err := s.utxos(httptest.NewRequest("POST", "https://api.aggro.pro/chain/utxos", strings.NewReader(`{"refs":[]}`)))
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := value.([]cardano.UTxO)
	if !ok || len(rows) != 0 {
		t.Fatalf("empty refs result=%v", value)
	}
}

func TestLiveOwnershipReadOverridesCachedAuthorityWithoutMutatingIt(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	f.mu.Lock()
	f.nodeOwner = privateKey(0x66)
	nodeOwner := f.nodeOwner
	f.mu.Unlock()
	currentAddress, err := cardano.FromKeys(keyHash(nodeOwner), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	h := f.server.Handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://api.aggro.pro/collections/cardano/"+f.policy+"?ownership=live", nil))
	var current store.Document
	if err = json.Unmarshal(w.Body.Bytes(), &current); err != nil || w.Code != 200 || store.String(current, "ownerAddress") != currentAddress || store.String(current, "ownerStakeKey") != "" || store.Number(current, "royaltyBps") != 250 {
		t.Fatalf("live ownership did not use node: status=%d body=%s error=%v", w.Code, w.Body.String(), err)
	}
	_, cachedAddress, _ := f.ownerDetails()
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://api.aggro.pro/collections/cardano/"+f.policy, nil))
	var cached store.Document
	if err = json.Unmarshal(w.Body.Bytes(), &cached); err != nil || w.Code != 200 || store.String(cached, "ownerAddress") != cachedAddress {
		t.Fatalf("live read changed cached authority: status=%d body=%s error=%v", w.Code, w.Body.String(), err)
	}
}
