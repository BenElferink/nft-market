package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
)

func ledgerFixtureResponse() string {
	return fmt.Sprintf(`{"result":[{"transaction":{"id":%q},"index":0,"address":"addr1v9knw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpgd7ragk","value":{"ada":{"lovelace":9007199254740993},%q:{"41":9007199254740993}},"datum":"01"}]}`, strings.Repeat("aa", 32), strings.Repeat("bb", 28))
}
func ledgerFixtureClient(t *testing.T, response string) *Client {
	t.Helper()
	c := New(config.Config{Public: config.Public{Network: "mainnet"}, OgmiosURL: "https://node.fixture.invalid"})
	c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var envelope map[string]any
		if e := json.NewDecoder(r.Body).Decode(&envelope); e != nil {
			t.Fatal(e)
		}
		if envelope["method"] != "queryLedgerState/utxo" {
			t.Fatalf("resolved inputs with unexpected method: %v", envelope["method"])
		}
		return fixtureHTTP(200, response), nil
	})
	return c
}
func TestResolveLedgerReferencesAndLargeIntegers(t *testing.T) {
	c := ledgerFixtureClient(t, ledgerFixtureResponse())
	rows, e := c.Resolve(context.Background(), []cardano.Ref{{TxHash: strings.Repeat("aa", 32), Index: 0}})
	if e != nil {
		t.Fatal(e)
	}
	if len(rows) != 1 || rows[0].Lovelace != "9007199254740993" || rows[0].Quantity(strings.Repeat("bb", 28)+"41").String() != "9007199254740993" || rows[0].DatumType != "inline" || rows[0].Datum != "01" {
		t.Fatalf("ledger mapping lost precision or datum: %#v", rows)
	}
	c = ledgerFixtureClient(t, `{"result":[]}`)
	rows, e = c.Resolve(context.Background(), []cardano.Ref{{TxHash: strings.Repeat("aa", 32), Index: 0}})
	if e != nil || len(rows) != 0 {
		t.Fatal("spent input must resolve to empty live ledger rows")
	}
}
func TestResolveRejectsDuplicateAndUnexpectedReferences(t *testing.T) {
	ref := cardano.Ref{TxHash: strings.Repeat("aa", 32), Index: 0}
	c := ledgerFixtureClient(t, ledgerFixtureResponse())
	if _, e := c.Resolve(context.Background(), []cardano.Ref{ref, ref}); e == nil {
		t.Fatal("duplicate requested refs accepted")
	}
	cases := map[string]string{"unexpected": strings.Replace(ledgerFixtureResponse(), strings.Repeat("aa", 32), strings.Repeat("cc", 32), 1), "duplicate response": `{"result":[` + strings.TrimSuffix(strings.TrimPrefix(ledgerFixtureResponse(), `{"result":[`), `]}`) + `,` + strings.TrimSuffix(strings.TrimPrefix(ledgerFixtureResponse(), `{"result":[`), `]}`) + `]}`}
	for name, response := range cases {
		t.Run(name, func(t *testing.T) {
			c := ledgerFixtureClient(t, response)
			if _, e := c.Resolve(context.Background(), []cardano.Ref{ref}); e == nil {
				t.Fatal("invalid ledger identity accepted")
			}
		})
	}

	// Keep the response count valid so duplicate identity detection must catch it.
	c = ledgerFixtureClient(t, cases["duplicate response"])
	if _, e := c.Resolve(context.Background(), []cardano.Ref{ref, {TxHash: strings.Repeat("dd", 32), Index: 0}}); e == nil {
		t.Fatal("duplicate response identity accepted despite missing requested ref")
	}
}
func TestResolveRejectsMalformedLedgerWireData(t *testing.T) {
	raw := ledgerFixtureResponse()
	cases := map[string][2]string{"negative ADA": {"9007199254740993", "-1"}, "invalid index": {"\"index\":0", "\"index\":0.5"}, "bad index type": {"\"index\":0", "\"index\":\"oops\""}, "invalid datum": {"\"datum\":\"01\"", "\"datum\":\"zz\""}, "invalid asset name": {"\"41\":9007199254740993", "\"not-hex\":1"}, "invalid quantity": {"\"41\":9007199254740993", "\"41\":-1"}, "invalid address": {"addr1v9knw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpgd7ragk", "oops"}, "normalized duplicate units": {"\"41\":9007199254740993", "\"AA\":1,\"aa\":2"}}
	ref := cardano.Ref{TxHash: strings.Repeat("aa", 32), Index: 0}
	for name, replacement := range cases {
		t.Run(name, func(t *testing.T) {
			c := ledgerFixtureClient(t, strings.Replace(raw, replacement[0], replacement[1], 1))
			if _, e := c.Resolve(context.Background(), []cardano.Ref{ref}); e == nil {
				t.Fatal("malformed authoritative ledger response accepted")
			}
		})
	}
}

func TestResolvePreservesAuthoritativeReferenceScripts(t *testing.T) {
	for _, language := range []string{"plutus:v1", "plutus:v2", "plutus:v3", "native"} {
		t.Run(language, func(t *testing.T) {
			wire := "4100"
			if language == "native" {
				wire = "8200581c" + strings.Repeat("11", 28)
			}
			response := strings.Replace(ledgerFixtureResponse(), `"datum":"01"`, fmt.Sprintf(`"datum":"01","script":{"language":%q,"cbor":%q}`, language, wire), 1)
			c := ledgerFixtureClient(t, response)
			rows, e := c.Resolve(context.Background(), []cardano.Ref{{TxHash: strings.Repeat("aa", 32), Index: 0}})
			if e != nil {
				t.Fatal(e)
			}
			if len(rows) != 1 || rows[0].ReferenceScript == nil {
				t.Fatal("authoritative reference script was dropped")
			}
			expected := map[string]string{"plutus:v1": "PlutusV1", "plutus:v2": "PlutusV2", "plutus:v3": "PlutusV3", "native": "Native"}[language]
			if rows[0].ReferenceScript.CBOR != wire || rows[0].ReferenceScript.Language != expected {
				t.Fatalf("reference script changed across node boundary: %#v", rows[0].ReferenceScript)
			}
		})
	}
	for _, script := range []string{`{"language":"unknown","cbor":"4100"}`, `{"language":"plutus:v3","cbor":"zz"}`, `{"language":"native","cbor":"01"}`} {
		t.Run(script, func(t *testing.T) {
			response := strings.Replace(ledgerFixtureResponse(), `"datum":"01"`, `"datum":"01","script":`+script, 1)
			c := ledgerFixtureClient(t, response)
			if _, e := c.Resolve(context.Background(), []cardano.Ref{{TxHash: strings.Repeat("aa", 32), Index: 0}}); e == nil {
				t.Fatal("malformed authoritative reference script accepted")
			}
		})
	}
}
