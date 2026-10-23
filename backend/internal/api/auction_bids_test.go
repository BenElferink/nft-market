package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func auctionAPIFixtures(t *testing.T) (cardano.UTxO, []cardano.UTxO) {
	t.Helper()
	owner := strings.Repeat("11", 28)
	buyer := strings.Repeat("22", 28)
	fee := strings.Repeat("44", 28)
	unit := strings.Repeat("aa", 28) + "41"
	token := strings.Repeat("ab", 28)
	bytes := func(raw string) []byte { b, _ := hex.DecodeString(raw); return b }
	c := func(fields ...any) any { return cbor.Tag{Number: 121, Content: fields} }
	value := cardano.CNFTValue{"": big.NewInt(0), unit: big.NewInt(1), token: big.NewInt(7)}
	source := func(hash string, index uint32, datum any, coins string, assets []cardano.Asset) cardano.UTxO {
		raw, e := cardano.Encode(datum)
		if e != nil {
			t.Fatal(e)
		}
		h := blake2b.Sum256(raw)
		addressValue, e := common.NewAddressFromParts(common.AddressTypeScriptNone, common.AddressNetworkMainnet, bytes(hash), nil)
		if e != nil {
			t.Fatal(e)
		}
		return cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32), Index: index}, Address: addressValue.String(), Lovelace: coins, Assets: assets, DatumType: "hash", DatumHash: hex.EncodeToString(h[:]), Datum: hex.EncodeToString(raw)}
	}
	percents := &data.Map{Pairs: [][2]data.PlutusData{{data.NewByteString(bytes(owner)), data.NewInteger(big.NewInt(1000))}}}
	auction := source(cardano.CNFTAuctionHash, 0, c(bytes(owner), big.NewInt(1000), big.NewInt(2000), big.NewInt(50000000), percents, cbor.Tag{Number: 122, Content: []any{}}, bytes(cardano.CNFTEscrowHash), cardano.CNFTValueData(value), bytes(cardano.CNFTBidPolicy), bytes(cardano.CNFTActivityName), bytes(cardano.CNFTActivityPolicy), c(bytes(owner)), bytes("434e4654"), bytes(strings.Repeat("55", 28)), bytes(fee)), "3000000", []cardano.Asset{{Unit: unit, Quantity: "1"}, {Unit: token, Quantity: "7"}})
	bids := []cardano.UTxO{}
	for i := uint32(1); i <= 3; i++ {
		wanted := value
		if i == 2 {
			wanted = cardano.CNFTValue{"": big.NewInt(0), unit: big.NewInt(1)}
		}
		bid := source(cardano.CNFTEscrowHash, i, c(bytes(buyer), c(big.NewInt(60000000), cardano.CNFTValueData(wanted), big.NewInt(1), big.NewInt(900)), bytes(cardano.CNFTAuctionHash), bytes(cardano.CNFTBidPolicy)), "63000000", []cardano.Asset{{Unit: cardano.CNFTBidPolicy + cardano.CNFTEscrowHash, Quantity: "1"}})
		bids = append(bids, bid)
	}
	return auction, bids
}
func TestCNFTAuctionBidDiscoveryAuthenticatesCompleteSources(t *testing.T) {
	auction, bids := auctionAPIFixtures(t)
	datum, _ := cardano.ParseCNFTAuction(auction, "mainnet")
	qualified := qualifiedCNFTAuctionBids(datum, bids, "mainnet")
	if len(qualified) != 2 {
		t.Fatal("incomplete wanted basket qualified", qualified)
	}
	bids[0].DatumHash = strings.Repeat("00", 32)
	if rows := qualifiedCNFTAuctionBids(datum, bids, "mainnet"); len(rows) != 1 {
		t.Fatal("forged datum authenticated", rows)
	}
}
func TestCNFTAuctionBidRouteUsesMembershipAndBoundedLiveReferences(t *testing.T) {
	db := integrationDB(t)
	auction, bids := auctionAPIFixtures(t)
	listing, _, _, e := cardano.CNFTAuctionDocuments(auction, "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	if e = store.UpsertListing(context.Background(), db.Pool, listing, "auction"); e != nil {
		t.Fatal(e)
	}
	for _, bid := range bids {
		_, offer, _, e := cardano.CNFTAuctionDocuments(bid, "mainnet")
		if e != nil {
			t.Fatal(e)
		}
		if e = store.UpsertOffer(context.Background(), db.Pool, offer, "auction"); e != nil {
			t.Fatal(e)
		}
	}
	queries := [][]cardano.Ref{}
	rows := append([]cardano.UTxO{auction}, bids...)
	c := config.Config{Public: config.Public{Network: "mainnet"}, OgmiosURL: "https://auction.fixture", KupoURL: "https://auction.fixture"}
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
			t.Fatal("unbounded or arbitrary query", request)
		}
		refs := []cardano.Ref{}
		result := []store.Document{}
		for _, ref := range request.Params.Refs {
			refs = append(refs, cardano.Ref{TxHash: ref.Transaction.ID, Index: ref.Index})
			for _, u := range rows {
				if u.TxHash != ref.Transaction.ID || u.Index != ref.Index || u.Index == 3 {
					continue
				}
				value := store.Document{"ada": store.Document{"lovelace": u.Lovelace}}
				for _, a := range u.Assets {
					if value[a.Unit[:56]] == nil {
						value[a.Unit[:56]] = store.Document{}
					}
					value[a.Unit[:56]].(store.Document)[a.Unit[56:]] = a.Quantity
				}
				result = append(result, store.Document{"transaction": store.Document{"id": u.TxHash}, "index": u.Index, "address": u.Address, "value": value, "datumHash": u.DatumHash})
			}
		}
		queries = append(queries, refs)
		return rateResponse(200, string(store.JSON(store.Document{"jsonrpc": "2.0", "result": result}))), nil
	})
	s := Server{DB: db, Provider: p, Config: c}
	r := httptest.NewRequest("GET", "https://api.example/listings/auction/auction-bids", nil)
	r.SetPathValue("id", store.String(listing, "id"))
	response, e := s.auctionBids(r)
	if e != nil {
		t.Fatal(e)
	}
	result := response.(store.Document)
	qualified := result["bids"].([]store.Document)
	if len(qualified) != 1 || qualified[0]["id"] != "cnft-v3-escrow:"+bids[0].Ref.String() || result["hasMore"] != false || len(queries) != 2 || len(queries[0]) != 1 || len(queries[1]) != 3 {
		t.Fatal("spent/incomplete bids or broad discovery", result, queries)
	}
	if _, e = projectResponse("GET /listings/{id}/auction-bids", response); e != nil {
		t.Fatal("public response schema", e)
	}
}
