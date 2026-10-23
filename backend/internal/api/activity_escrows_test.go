package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func exchangeAPIFixtures(t *testing.T) (cardano.UTxO, []cardano.UTxO) {
	t.Helper()
	bytes := func(s string) []byte { b, _ := hex.DecodeString(s); return b }
	c := func(index uint64, f ...any) any { return cbor.Tag{Number: 121 + index, Content: f} }
	address, _ := common.NewAddressFromParts(common.AddressTypeScriptNone, common.AddressNetworkMainnet, bytes(cardano.CNFTExchangerHash), nil)
	source := func(index uint32, d any, v cardano.CNFTValue) cardano.UTxO {
		raw, e := cardano.Encode(d)
		if e != nil {
			t.Fatal(e)
		}
		hash := blake2b.Sum256(raw)
		coins, assets := cardano.CNFTValueAssets(v)
		return cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("c", 64), Index: index}, Address: address.String(), Lovelace: coins.String(), Assets: assets, Datum: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(hash[:]), DatumType: "hash"}
	}
	counter := source(0, c(1, c(0, big.NewInt(10), bytes(cardano.CNFTActivityPolicy), bytes(cardano.CNFTActivityName))), cardano.CNFTValue{"": big.NewInt(5000000), cardano.CNFTCounterUnit: big.NewInt(1), cardano.CNFTRewardUnit: big.NewInt(100)})
	escrows := []cardano.UTxO{}
	for i := uint32(1); i <= 3; i++ {
		unit := cardano.CNFTActivityPolicy + cardano.CNFTActivityName
		if i == 2 {
			unit = cardano.CNFTIncompatibleActivityPolicy + cardano.CNFTActivityName
		}
		escrows = append(escrows, source(i, c(0, c(0, bytes(strings.Repeat("11", 28)))), cardano.CNFTValue{"": big.NewInt(3000000), unit: big.NewInt(3)}))
	}
	return counter, escrows
}
func TestCNFTActivityEscrowDiscoveryBindsCounterAndFreshIndexedSources(t *testing.T) {
	db, ctx := integrationDB(t), context.Background()
	counter, escrows := exchangeAPIFixtures(t)
	for _, u := range escrows {
		d, e := cardano.CNFTExchangeEscrowDocument(u)
		if e != nil {
			t.Fatal(e)
		}
		if e = store.UpsertOffer(ctx, db.Pool, d, "activity"); e != nil {
			t.Fatal(e)
		}
	}
	rows := append([]cardano.UTxO{counter}, escrows...)
	queries := [][]cardano.Ref{}
	c := config.Config{Public: config.Public{Network: "mainnet"}, OgmiosURL: "https://activity.fixture", KupoURL: "https://activity.fixture"}
	p := provider.New(c)
	p.HTTP.Transport = rateTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/datums/") {
			for _, u := range rows {
				if strings.TrimPrefix(r.URL.Path, "/datums/") == u.DatumHash {
					return rateResponse(200, string(store.JSON(store.Document{"datum": u.Datum}))), nil
				}
			}
			return rateResponse(404, "null"), nil
		}
		if strings.HasPrefix(r.URL.Path, "/matches/") {
			v := store.Document{}
			for _, a := range counter.Assets {
				v[a.Unit] = a.Quantity
			}
			return rateResponse(200, string(store.JSON([]store.Document{{"transaction_id": counter.TxHash, "output_index": counter.Index, "address": counter.Address, "value": store.Document{"coins": counter.Lovelace, "assets": v}, "datum_hash": counter.DatumHash, "datum_type": "hash"}}))), nil
		}
		var request struct {
			Method string `json:"method"`
			Params struct {
				Refs []struct {
					Transaction struct {
						ID string `json:"id"`
					} `json:"transaction"`
					Index uint32 `json:"index"`
				} `json:"outputReferences"`
			} `json:"params"`
		}
		if e := json.NewDecoder(r.Body).Decode(&request); e != nil {
			t.Fatal(e)
		}
		if request.Method != "queryLedgerState/utxo" || len(request.Params.Refs) > 32 {
			t.Fatal("unbounded Activity discovery", request)
		}
		refs := []cardano.Ref{}
		result := []store.Document{}
		for _, ref := range request.Params.Refs {
			refs = append(refs, cardano.Ref{TxHash: ref.Transaction.ID, Index: ref.Index})
			for _, u := range rows {
				if u.TxHash != ref.Transaction.ID || u.Index != ref.Index || u.Index == 3 {
					continue
				}
				v := store.Document{"ada": store.Document{"lovelace": u.Lovelace}}
				for _, a := range u.Assets {
					if v[a.Unit[:56]] == nil {
						v[a.Unit[:56]] = store.Document{}
					}
					v[a.Unit[:56]].(store.Document)[a.Unit[56:]] = a.Quantity
				}
				result = append(result, store.Document{"transaction": store.Document{"id": u.TxHash}, "index": u.Index, "address": u.Address, "value": v, "datumHash": u.DatumHash})
			}
		}
		queries = append(queries, refs)
		return rateResponse(200, string(store.JSON(store.Document{"jsonrpc": "2.0", "result": result}))), nil
	})
	s := Server{DB: db, Provider: p, Config: c}
	r := httptest.NewRequest("GET", "https://api.example/offers/activity/activity-escrows", nil)
	r.SetPathValue("id", "cnft-v3-exchanger:"+escrows[0].Ref.String())
	out, e := s.activityEscrows(r)
	if e != nil {
		t.Fatal(e)
	}
	result := out.(store.Document)
	qualified := result["escrows"].([]store.Document)
	state := result["counter"].(*cardano.CNFTExchangeCounter)
	if len(qualified) != 1 || state.Source.Ref != counter.Ref || state.BurnQuantity != "0" || state.RewardRate != "1" || result["hasMore"] != false || len(queries) != 3 || len(queries[2]) != 3 {
		t.Fatal("unqualified/stale or unbounded Activity discovery", result, queries)
	}
	if _, e = projectResponse("GET /offers/{id}/activity-escrows", out); e != nil {
		t.Fatal("Activity public response schema", e)
	}
	global := httptest.NewRequest("GET", "https://api.example/market/activity-escrows", nil)
	inventory, err := s.marketActivityEscrows(global)
	if err != nil {
		t.Fatal("seedless Activity frontdoor", err)
	}
	if len(inventory.(store.Document)["escrows"].([]store.Document)) != 1 {
		t.Fatal("seedless inventory lost authentic sources", inventory)
	}
	if _, err = projectResponse("GET /market/activity-escrows", inventory); err != nil {
		t.Fatal("seedless Activity response schema", err)
	}
	r = httptest.NewRequest("GET", "https://api.example/offers/activity/activity-escrows?cursor=invalid", nil)
	r.SetPathValue("id", "cnft-v3-exchanger:"+escrows[0].Ref.String())
	if _, e = s.activityEscrows(r); e == nil {
		t.Fatal("invalid Activity cursor accepted")
	}
}
