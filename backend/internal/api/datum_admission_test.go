package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"golang.org/x/crypto/blake2b"
)

type datumFallbackAdmission struct {
	requests, failAt atomic.Int64
	failure          atomic.Int32
	cooldowns        atomic.Int32
}

func (a *datumFallbackAdmission) ReserveProviderRequest(context.Context, store.AdmissionPort, int16, int) (store.AdmissionDecision, error) {
	n := a.requests.Add(1)
	if a.failure.Load() != 0 && n >= a.failAt.Load() {
		if a.failure.Load() == 2 {
			return store.AdmissionDecision{}, errors.New("fixture-private admission store failure")
		}
		return store.AdmissionDecision{RetryAfter: 2 * time.Second}, nil
	}
	return store.AdmissionDecision{Allowed: true}, nil
}
func (*datumFallbackAdmission) ProviderSession(_ context.Context, _ string, r store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	return store.ProviderSessionDecision{AdmissionDecision: store.AdmissionDecision{Allowed: true}, Token: max(1, r.Token), UsableFor: 8 * time.Second}, nil
}
func (*datumFallbackAdmission) RecordProviderMetric(context.Context, store.AdmissionPort, string, int) error {
	return nil
}
func (a *datumFallbackAdmission) ProviderCooldown(context.Context, store.AdmissionPort, time.Duration) error {
	a.cooldowns.Add(1)
	return nil
}

type datumFallbackTransport func(*http.Request) (*http.Response, error)

func (f datumFallbackTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type datumFallbackFixture struct {
	server                        *Server
	handler                       http.Handler
	admission                     *datumFallbackAdmission
	kupoURL, koiosURL, hash, cbor string
	kupoStatus, koiosStatus       atomic.Int32
	koiosFound                    atomic.Bool
	kupoCalls, koiosCalls         atomic.Int32
	blockfrostCalls, reservations atomic.Int32
	proofCalls, checkpoints       atomic.Int32
}

// Every upstream request is either loopback or rewritten to loopback before
// transport. The public handler needs no SQL, real provider key or cloud access.
func newDatumFallbackFixture(t *testing.T, managedKoios bool) *datumFallbackFixture {
	t.Helper()
	f := &datumFallbackFixture{admission: &datumFallbackAdmission{}, cbor: "d8799f1801ff"}
	wire, err := hex.DecodeString(f.cbor)
	if err != nil {
		t.Fatal(err)
	}
	sum := blake2b.Sum256(wire)
	f.hash = hex.EncodeToString(sum[:])
	f.kupoStatus.Store(404)
	f.koiosStatus.Store(200)
	point := provider.Point{Slot: 1000, Hash: strings.Repeat("d", 64)}
	koios := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.koiosCalls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/koios/datum_info" {
			t.Error("unexpected Koios request", r.Method, r.URL.Path)
			http.Error(w, "fixture route", 400)
			return
		}
		var request struct {
			Hashes []string `json:"_datum_hashes"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Hashes) != 1 || request.Hashes[0] != f.hash {
			t.Error("Koios request changed the datum identity")
		}
		if status := int(f.koiosStatus.Load()); status != 200 {
			http.Error(w, "fixture unavailable", status)
			return
		}
		rows := []store.Document{}
		if f.koiosFound.Load() {
			rows = append(rows, store.Document{"datum_hash": f.hash, "bytes": f.cbor})
		}
		respond(w, 200, rows)
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/kupo/checkpoints":
			f.checkpoints.Add(1)
			respond(w, 200, []provider.Point{point})
		case strings.HasPrefix(r.URL.Path, "/kupo/datums/"):
			f.kupoCalls.Add(1)
			if r.Method != http.MethodGet || r.URL.Path != "/kupo/datums/"+f.hash {
				t.Error("unexpected Kupo datum request", r.Method, r.URL.Path)
			}
			if status := int(f.kupoStatus.Load()); status != 200 {
				http.Error(w, "fixture unavailable", status)
				return
			}
			respond(w, 200, store.Document{"datum": f.cbor})
		case r.URL.Path == "/koios/datum_info":
			koios.ServeHTTP(w, r)
		case r.URL.Path == "/blockfrost/api/v0/scripts/datum/"+f.hash+"/cbor":
			f.blockfrostCalls.Add(1)
			respond(w, 200, store.Document{"cbor": f.cbor})
		case r.URL.Path == "/ogmios":
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer socket.CloseNow()
			_, raw, err := socket.Read(r.Context())
			if err != nil {
				t.Error(err)
				return
			}
			var request store.Document
			if json.Unmarshal(raw, &request) != nil {
				t.Error("invalid fixture Ogmios request")
				return
			}
			f.proofCalls.Add(1)
			var result store.Document
			switch request["method"] {
			case "queryNetwork/genesisConfiguration":
				result = store.Document{"networkMagic": 764824073}
			case "findIntersection":
				result = store.Document{"intersection": store.Document{"slot": point.Slot, "id": point.Hash}}
			default:
				t.Error("unexpected verification method", request["method"])
				return
			}
			if err := socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request["id"], "result": result})); err != nil {
				t.Error(err)
			}
		default:
			t.Error("unexpected fixture request", r.Method, r.URL.Path)
			http.Error(w, "fixture route", 400)
		}
	}))
	t.Cleanup(upstream.Close)
	f.kupoURL, f.koiosURL = upstream.URL+"/kupo", upstream.URL+"/koios"
	koiosOrigin := upstream.URL
	if !managedKoios {
		peer := httptest.NewServer(koios)
		t.Cleanup(peer.Close)
		f.koiosURL, koiosOrigin = peer.URL+"/koios", peer.URL
	}
	c := config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: f.kupoURL, KoiosURL: f.koiosURL, OgmiosURL: upstream.URL + "/ogmios", ProviderAdmission: config.ProviderAdmission{Required: true, QueueWait: 50 * time.Millisecond}}
	p := provider.New(c)
	p.Admission = f.admission
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	t.Cleanup(transport.CloseIdleConnections)
	upstreamURL, _ := url.Parse(upstream.URL)
	koiosURL, _ := url.Parse(koiosOrigin)
	p.HTTP.Transport = datumFallbackTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme == "https" && r.URL.Host == "cardano-mainnet.blockfrost.io" && r.URL.Path == "/api/v0/scripts/datum/"+f.hash+"/cbor" {
			copy := r.Clone(r.Context())
			copy.URL.Scheme, copy.URL.Host = upstreamURL.Scheme, upstreamURL.Host
			copy.URL.Path = "/blockfrost" + r.URL.Path
			return transport.RoundTrip(copy)
		}
		if r.URL.Scheme != "http" || (r.URL.Host != upstreamURL.Host && r.URL.Host != koiosURL.Host) {
			t.Error("refused non-loopback fixture target", r.URL.Host)
			return nil, errors.New("fixture refused external I/O")
		}
		return transport.RoundTrip(r)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Verify(ctx, nil); err != nil {
		t.Fatal("loopback identity verification failed", err)
	}
	if f.proofCalls.Load() != 2 || f.checkpoints.Load() != 1 {
		t.Fatal("fixture did not establish real cached provider verification")
	}
	f.server = &Server{Config: c, Provider: p}
	f.handler = f.server.Handler()
	f.enableBlockfrost(true, nil)
	return f
}

func (f *datumFallbackFixture) enableBlockfrost(allowed bool, failure error) {
	f.server.Provider.Config.BlockfrostKey = "synthetic-fixture-key"
	f.server.Provider.Config.BlockfrostFallbackUntil = time.Now().Add(time.Minute)
	f.server.Provider.BlockfrostBudget = func(context.Context) (bool, error) {
		f.reservations.Add(1)
		return allowed, failure
	}
}
func (f *datumFallbackFixture) get() *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/chain/datum/"+f.hash, nil))
	return w
}
func (f *datumFallbackFixture) assertOriginal(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	var response struct {
		CBOR string `json:"cbor"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.CBOR != f.cbor {
		t.Fatalf("original datum was not preserved: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestPublicDatumAdmissionStopsFallbackAndDoesNotCacheFailures(t *testing.T) {
	for _, boundary := range []string{"kupo", "managed-koios"} {
		for _, failure := range []string{"denied", "missing", "store-error", "upstream-429"} {
			t.Run(boundary+"/"+failure, func(t *testing.T) {
				f := newDatumFallbackFixture(t, boundary == "managed-koios")
				p := f.server.Provider
				if failure == "missing" {
					p.Admission = nil
					if boundary == "managed-koios" {
						// With no Kupo lookup, the same physical port is still managed
						// through UTxORPC; Koios must preserve its admission failure.
						p.Config.KupoURL = ""
						p.Config.UTxORPCURL = f.koiosURL
					}
				}
				if failure == "upstream-429" {
					if boundary == "kupo" {
						f.kupoStatus.Store(429)
					} else {
						f.koiosStatus.Store(429)
					}
				}
				for attempt := int32(1); attempt <= 2; attempt++ {
					if failure == "denied" || failure == "store-error" {
						steps := int64(1)
						if boundary == "managed-koios" {
							steps = 2 // Kupo 404, then managed Koios admission.
						}
						f.admission.failAt.Store(f.admission.requests.Load() + steps)
						f.admission.failure.Store(1)
						if failure == "store-error" {
							f.admission.failure.Store(2)
						}
					}
					w := f.get()
					status, retry := 503, ""
					if failure == "denied" {
						status, retry = 429, "2"
					} else if failure == "upstream-429" {
						status, retry = 429, "1"
					}
					if w.Code != status || w.Header().Get("Retry-After") != retry || strings.Contains(w.Body.String(), "fixture-private") {
						t.Errorf("admission failure was changed or leaked: status=%d retry=%q body=%s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
					}
					wantKupo, wantKoios := int32(0), int32(0)
					if boundary == "managed-koios" && failure != "missing" || boundary == "kupo" && failure == "upstream-429" {
						wantKupo = attempt
					}
					if boundary == "managed-koios" && failure == "upstream-429" {
						wantKoios = attempt
					}
					if f.kupoCalls.Load() != wantKupo || f.koiosCalls.Load() != wantKoios || f.blockfrostCalls.Load() != 0 || f.reservations.Load() != 0 {
						t.Errorf("admission reached a later provider or was cached: kupo=%d/%d koios=%d/%d blockfrost=%d reservations=%d", f.kupoCalls.Load(), wantKupo, f.koiosCalls.Load(), wantKoios, f.blockfrostCalls.Load(), f.reservations.Load())
					}
				}
				// The identical hash succeeds immediately after admission recovers;
				// neither infrastructure errors nor 429 may be negative-cached.
				p.Admission = f.admission
				p.Config.KupoURL = f.kupoURL
				f.admission.failure.Store(0)
				f.kupoStatus.Store(200)
				before := f.kupoCalls.Load()
				f.assertOriginal(t, f.get())
				if f.kupoCalls.Load() != before+1 || f.proofCalls.Load() != 2 || f.checkpoints.Load() != 1 {
					t.Error("recovery reused a failed lookup or bypassed the intended cached identity proof")
				}
			})
		}
	}
}

func TestPublicDatumNotFoundStillFallsBackToKoios(t *testing.T) {
	f := newDatumFallbackFixture(t, false)
	f.koiosFound.Store(true)
	f.assertOriginal(t, f.get())
	if f.kupoCalls.Load() != 1 || f.koiosCalls.Load() != 1 || f.blockfrostCalls.Load() != 0 || f.reservations.Load() != 0 {
		t.Fatal("ordinary Kupo 404 did not retain bounded Koios fallback")
	}
}

func TestPublicDatumNotFoundRetainsBlockfrostControls(t *testing.T) {
	for _, mode := range []string{"disabled", "missing-budget", "denied", "budget-error", "allowed"} {
		t.Run(mode, func(t *testing.T) {
			f := newDatumFallbackFixture(t, false)
			switch mode {
			case "disabled":
				f.server.Provider.Config.BlockfrostFallbackUntil = time.Now().Add(-time.Second)
			case "missing-budget":
				f.server.Provider.BlockfrostBudget = nil
			case "denied":
				f.enableBlockfrost(false, nil)
			case "budget-error":
				f.enableBlockfrost(false, errors.New("fixture-private budget store failure"))
			}
			w := f.get()
			wantCalls, wantReservations := int32(0), int32(0)
			if mode == "allowed" {
				f.assertOriginal(t, w)
				wantCalls, wantReservations = 1, 1
			} else if w.Code != 503 || strings.Contains(w.Body.String(), "fixture-private") {
				t.Fatalf("disabled or denied fallback changed its error: %d %s", w.Code, w.Body.String())
			}
			if mode == "denied" || mode == "budget-error" {
				wantReservations = 1
			}
			if f.kupoCalls.Load() != 1 || f.koiosCalls.Load() != 1 || f.blockfrostCalls.Load() != wantCalls || f.reservations.Load() != wantReservations {
				t.Fatalf("Blockfrost controls changed: kupo=%d koios=%d blockfrost=%d/%d reservations=%d/%d", f.kupoCalls.Load(), f.koiosCalls.Load(), f.blockfrostCalls.Load(), wantCalls, f.reservations.Load(), wantReservations)
			}
		})
	}
}
