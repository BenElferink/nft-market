package provider

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"golang.org/x/crypto/blake2b"
)

func datumFixture() (string, string) {
	b := []byte{0xd8, 0x79, 0x80}
	h := blake2b.Sum256(b)
	return hex.EncodeToString(h[:]), hex.EncodeToString(b)
}
func TestDatumProviderRoutingAuthenticatesBytesAndDistinguishesFailures(t *testing.T) {
	hash, datum := datumFixture()
	for _, scenario := range []string{"kupo", "kupo-null", "kupo-malformed", "kupo-empty", "koios-null", "koios", "empty", "kupo403", "koios429", "koios-timeout", "malformed", "mismatch", "emergency", "emergency404"} {
		t.Run(scenario, func(t *testing.T) {
			c := New(config.Config{Public: config.Public{Network: "mainnet"}, KupoURL: "https://kupo.fixture.invalid", KoiosURL: "https://koios.fixture.invalid/api/v1", BlockfrostKey: "private"})
			if strings.HasPrefix(scenario, "emergency") {
				c.Config.BlockfrostFallbackUntil = time.Now().Add(time.Minute)
				c.BlockfrostBudget = func(context.Context) (bool, error) { return true, nil }
			}
			var calls []string
			c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.URL.Host)
				switch r.URL.Host {
				case "kupo.fixture.invalid":
					if scenario == "kupo" {
						return fixtureHTTP(200, `{"datum":"`+datum+`"}`), nil
					}
					if scenario == "kupo-null" {
						return fixtureHTTP(200, `null`), nil
					}
					if scenario == "kupo-empty" {
						return fixtureHTTP(200, `{"datum":""}`), nil
					}
					if scenario == "kupo-malformed" {
						return fixtureHTTP(200, `{}`), nil
					}
					if scenario == "kupo403" {
						return fixtureHTTP(403, `{}`), nil
					}
					return fixtureHTTP(404, `{}`), nil
				case "koios.fixture.invalid":
					if scenario == "koios-null" {
						return fixtureHTTP(200, `null`), nil
					}
					if scenario == "koios429" {
						return fixtureHTTP(429, `{}`), nil
					}
					if scenario == "koios-timeout" {
						return nil, context.DeadlineExceeded
					}
					if scenario == "koios" {
						return fixtureHTTP(200, `[{"datum_hash":"`+hash+`","bytes":"`+datum+`"}]`), nil
					}
					if scenario == "malformed" {
						return fixtureHTTP(200, `[{"datum_hash":"`+hash+`","bytes":"ff"}]`), nil
					}
					if scenario == "mismatch" {
						return fixtureHTTP(200, `[{"datum_hash":"`+hash+`","bytes":"00"}]`), nil
					}
					return fixtureHTTP(200, `[]`), nil
				default:
					if scenario != "emergency" && scenario != "emergency404" {
						t.Fatal("unexpected Blockfrost")
					}
					if scenario == "emergency404" {
						return fixtureHTTP(404, `{}`), nil
					}
					return fixtureHTTP(200, `{"cbor":"`+datum+`"}`), nil
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			got, err := c.Datum(ctx, hash)
			switch scenario {
			case "kupo", "koios", "emergency":
				if err != nil || got != datum {
					t.Fatalf("%q %v", got, err)
				}
			case "empty", "kupo-null", "emergency404":
				if !errors.Is(err, ErrDatumUnavailable) {
					t.Fatal(err)
				}
			default:
				if err == nil || errors.Is(err, ErrDatumUnavailable) {
					t.Fatalf("failure hidden: %v", err)
				}
			}
			if scenario == "kupo" && len(calls) != 1 {
				t.Fatal(calls)
			}
		})
	}
}
