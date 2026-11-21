package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testsupport"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/coder/websocket"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func encoded(t *testing.T, v any) []byte {
	t.Helper()
	b, err := cardano.Encode(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func privateKey(seed byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32))
}
func keyHash(key ed25519.PrivateKey) string { return cardano.KeyHash(key.Public().(ed25519.PublicKey)) }
func signProof(t *testing.T, message, address string, key ed25519.PrivateKey, timestamp int64) proof {
	t.Helper()
	a, err := common.NewAddress(address)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := a.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	protected := encoded(t, map[any]any{int64(1): int64(-8), "address": raw})
	payload := []byte(message)
	signature := ed25519.Sign(key, encoded(t, []any{"Signature1", protected, []byte{}, payload}))
	return proof{Signature: hex.EncodeToString(encoded(t, []any{protected, map[any]any{}, payload, signature})), Key: hex.EncodeToString(encoded(t, map[int64]any{1: int64(1), 3: int64(-8), -1: int64(6), -2: []byte(key.Public().(ed25519.PublicKey))})), Timestamp: timestamp}
}
func publicStatus(t *testing.T, err error, want int) {
	t.Helper()
	var pe publicError
	if !errors.As(err, &pe) || pe.Status != want {
		t.Fatalf("error=%v want public status %d", err, want)
	}
}

// The release and chain below are private fixtures. They exercise identity and
// ownership queries; they are not deployable contract artifacts or mainnet data.
type ownershipFixture struct {
	t                    *testing.T
	server               *Server
	policy               string
	mu                   sync.RWMutex
	owner                ed25519.PrivateKey
	stake                ed25519.PrivateKey
	registered           bool
	rootQuantity         string
	duplicateRecord      bool
	nodeOwner            ed25519.PrivateKey
	nodeSpent            bool
	nodeRootQuantity     string
	nodeRootWrongAddress bool
	nodeBadRootDatum     bool
	nodeHashOnlyRecord   bool
	rootMissing          bool
	rootDuplicate        bool
	nodeRootSpent        bool
	nodeHashOnlyRoot     bool
}

// Caller holds f.mu while choosing the current private chain state.
func (f *ownershipFixture) registryDatum(ownerKey ed25519.PrivateKey) string {
	p, _ := hex.DecodeString(f.policy)
	owner, _ := hex.DecodeString(keyHash(ownerKey))
	stake := cbor.Tag{Number: 122, Content: []any{}}
	if f.stake != nil {
		raw, _ := hex.DecodeString(keyHash(f.stake))
		stake = cbor.Tag{Number: 121, Content: []any{raw}}
	}
	return hex.EncodeToString(encoded(f.t, cbor.Tag{Number: 121, Content: []any{p, owner, uint64(250), bytes.Repeat([]byte{0x55}, 32), stake, cbor.Tag{Number: 122, Content: []any{}}}}))
}
func (f *ownershipFixture) rootDatum() string {
	link := cbor.Tag{Number: 122, Content: []any{}}
	if f.registered {
		p, _ := hex.DecodeString(f.policy)
		link = cbor.Tag{Number: 121, Content: []any{p}}
	}
	return hex.EncodeToString(encoded(f.t, cbor.Tag{Number: 121, Content: []any{link}}))
}

func newOwnershipFixture(t *testing.T, db *store.DB, enterprise bool) *ownershipFixture {
	t.Helper()
	f := &ownershipFixture{t: t, policy: strings.Repeat("a", 56), owner: privateKey(0x33), registered: true, rootQuantity: "1"}
	if !enterprise {
		f.stake = privateKey(0x44)
	}
	service, err := cardano.FromKeys(keyHash(f.owner), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	release := &config.Release{ID: "private-qa", Network: "mainnet", Seed: strings.Repeat("b", 64) + "#0", BlueprintSHA256: strings.Repeat("c", 64), ServiceAddress: service, Scripts: map[string]config.Script{}}
	for i, name := range []string{"ask", "bid", "registry"} {
		raw := []byte{byte(i + 1)}
		hash := common.PlutusV3Script(raw).Hash()
		address, err := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, hash[:], nil)
		if err != nil {
			t.Fatal(err)
		}
		release.Scripts[name] = config.Script{CBOR: hex.EncodeToString(raw), Hash: hash.String(), Address: address.String(), Language: "PlutusV3"}
	}
	point := provider.Point{Slot: 1000, Hash: strings.Repeat("d", 64)}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ogmios" {
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer socket.Close(websocket.StatusNormalClosure, "done")
				for {
					_, raw, err := socket.Read(r.Context())
					if err != nil {
						return
					}
					var q map[string]any
					if err = json.Unmarshal(raw, &q); err != nil {
						t.Error(err)
						return
					}
					if q["method"] != "findIntersection" {
						t.Errorf("unexpected mock websocket method %v", q["method"])
						return
					}
					if err = socket.Write(r.Context(), websocket.MessageText, store.JSON(map[string]any{"jsonrpc": "2.0", "id": q["id"], "result": map[string]any{"intersection": map[string]any{"slot": point.Slot, "id": point.Hash}}})); err != nil {
						t.Error(err)
					}
				}
			}
			var q map[string]any
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				t.Error(err)
				http.Error(w, "invalid fixture JSON", 400)
				return
			}
			if q["method"] == "queryLedgerState/utxo" {
				f.mu.RLock()
				defer f.mu.RUnlock()
				params, _ := q["params"].(map[string]any)
				refs, _ := params["outputReferences"].([]any)
				rows := []store.Document{}
				for _, raw := range refs {
					ref, _ := raw.(map[string]any)
					transaction, _ := ref["transaction"].(map[string]any)
					hash, _ := transaction["id"].(string)
					name, quantity, datum := "", "1", ""
					if hash == strings.Repeat("e", 64) {
						if f.nodeRootSpent {
							continue
						}
						name = "414747524f5f5245474953545259"
						quantity = f.rootQuantity
						datum = f.rootDatum()
						if f.nodeRootQuantity != "" {
							quantity = f.nodeRootQuantity
						}
						if f.nodeBadRootDatum {
							datum = hex.EncodeToString(encoded(t, uint64(0)))
						}
					} else if hash == strings.Repeat("f", 64) && f.registered && !f.nodeSpent {
						name = f.policy
						owner := f.owner
						if f.nodeOwner != nil {
							owner = f.nodeOwner
						}
						datum = f.registryDatum(owner)
					} else {
						continue
					}
					registry := release.Scripts["registry"]
					address := registry.Address
					if hash == strings.Repeat("e", 64) && f.nodeRootWrongAddress {
						address = release.ServiceAddress
					}
					row := store.Document{"transaction": transaction, "index": ref["index"], "address": address, "value": store.Document{"ada": store.Document{"lovelace": 2000000}, registry.Hash: store.Document{name: quantity}}, "datum": datum}
					if hash == strings.Repeat("f", 64) && f.nodeHashOnlyRecord {
						delete(row, "datum")
						row["datumHash"] = strings.Repeat("9", 64)
					}
					if hash == strings.Repeat("e", 64) && f.nodeHashOnlyRoot {
						delete(row, "datum")
						row["datumHash"] = strings.Repeat("8", 64)
					}
					rows = append(rows, row)
				}
				respond(w, 200, store.Document{"jsonrpc": "2.0", "result": rows})
				return
			}
			if q["method"] == "queryNetwork/tip" {
				respond(w, 200, store.Document{"jsonrpc": "2.0", "result": store.Document{"slot": 1000 + 2160}})
				return
			}
			if q["method"] != "queryNetwork/genesisConfiguration" {
				t.Errorf("unexpected mock RPC method %v", q["method"])
				http.Error(w, "no public arbitrary RPC", 400)
				return
			}
			respond(w, 200, map[string]any{"jsonrpc": "2.0", "result": map[string]any{"networkMagic": 764824073}})
			return
		}
		if r.URL.Path == "/kupo/checkpoints" {
			respond(w, 200, []provider.Point{point})
			return
		}
		if r.URL.Path == "/kupo/datums/"+strings.Repeat("9", 64) {
			f.mu.RLock()
			defer f.mu.RUnlock()
			respond(w, 200, store.Document{"datum": f.registryDatum(f.owner)})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/kupo/matches/") {
			f.mu.RLock()
			defer f.mu.RUnlock()
			pattern := strings.TrimPrefix(r.URL.Path, "/kupo/matches/")
			registry := release.Scripts["registry"]
			unit := ""
			quantity := "1"
			txHash := strings.Repeat("e", 64)
			var datum any
			if pattern == registry.Hash+".414747524f5f5245474953545259" {
				if f.rootMissing {
					respond(w, 200, []provider.Match{})
					return
				}
				unit = registry.Hash + "414747524f5f5245474953545259"
				quantity = f.rootQuantity
				datum = f.rootDatum()
			} else if pattern == registry.Hash+"."+f.policy && f.registered {
				unit = registry.Hash + f.policy
				txHash = strings.Repeat("f", 64)
				datum = f.registryDatum(f.owner)
			} else {
				respond(w, 200, []provider.Match{})
				return
			}
			m := provider.Match{TxHash: txHash, Address: registry.Address, Datum: datum, DatumType: "inline", Created: &point}
			m.Value.Coins = json.Number("2000000")
			m.Value.Assets = map[string]json.Number{unit: json.Number(quantity)}
			rows := []provider.Match{m}
			if txHash == strings.Repeat("f", 64) && f.duplicateRecord {
				m.Index = 1
				rows = append(rows, m)
			}
			if txHash == strings.Repeat("e", 64) && f.rootDuplicate {
				m.Index = 1
				rows = append(rows, m)
			}
			respond(w, 200, rows)
			return
		}
		t.Errorf("unexpected private mock path %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(upstream.Close)
	c := config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073, Release: release, APIOrigin: "https://api.aggro.pro", StorefrontOrigin: "https://aggro.pro"}, KupoURL: upstream.URL + "/kupo", OgmiosURL: upstream.URL + "/ogmios", AllowedOrigins: map[string]bool{"https://aggro.pro": true}}
	f.server = &Server{Authorizer: feeCallerFunc(func(context.Context, string, any) (json.RawMessage, error) {
		return nil, errors.New("fixture has no stable accounting")
	}), DB: db, Provider: provider.New(c), Config: c, Media: media.Service{DB: db, Origin: c.Public.APIOrigin}}
	return f
}
func (f *ownershipFixture) ownerDetails() (string, string, ed25519.PrivateKey) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	stakeHash := ""
	signer := f.owner
	if f.stake != nil {
		stakeHash = keyHash(f.stake)
		signer = f.stake
	}
	address, err := cardano.FromKeys(keyHash(f.owner), stakeHash, "mainnet")
	if err != nil {
		f.t.Fatal(err)
	}
	stake := cardano.Stake(address)
	return stake, address, signer
}
func (f *ownershipFixture) settings(title string) settingsRequest {
	stake, address, signer := f.ownerDetails()
	b := settingsRequest{Title: title, Description: "QA\ncollection", OwnerStakeKey: stake, OwnerAddress: address, RoyaltyBPS: 250, Twitter: "qa_collection", proof: proof{Timestamp: time.Now().UnixMilli()}}
	signedAddress := stake
	if signedAddress == "" {
		signedAddress = address
	}
	b.proof = signProof(f.t, settingsMessage(f.policy, b), signedAddress, signer, b.Timestamp)
	return b
}
func (f *ownershipFixture) settingsRequest(b settingsRequest) *http.Request {
	r := httptest.NewRequest("PUT", "https://api.aggro.pro/collections/cardano/"+f.policy, bytes.NewReader(store.JSON(b)))
	r.SetPathValue("chain", "cardano")
	r.SetPathValue("policy", f.policy)
	return r
}
func (f *ownershipFixture) seedCollection() {
	f.t.Helper()
	stake, address, _ := f.ownerDetails()
	if _, err := f.server.DB.Pool.Exec(context.Background(), "INSERT INTO collections(chain,policy_id,nft_count,sync_status,catalog_epoch,body) VALUES('cardano',$1,1,'complete',0,$2::jsonb)", f.policy, store.JSON(store.Document{"chain": "cardano", "policyId": f.policy, "nftCount": 1, "title": "Before", "description": "", "socials": store.Document{}, "ownerAddress": address, "ownerStakeKey": stake, "royaltyBps": 250, "logo": "", "banner": ""})); err != nil {
		f.t.Fatal(err)
	}
}

func TestSignatureFreshnessBounds(t *testing.T) {
	now := time.Now().UnixMilli()
	for _, offset := range []int64{-299000, 0, 29000} {
		if !fresh(now + offset) {
			t.Errorf("valid timestamp offset %d rejected", offset)
		}
	}
	for _, stamp := range []int64{0, -1, now - 301000, now + 31000} {
		if fresh(stamp) {
			t.Errorf("invalid timestamp %d accepted", stamp)
		}
	}
	s := Server{}
	for _, stamp := range []int64{0, now - 301000, now + 31000} {
		_, _, _, err := s.authorize(context.Background(), strings.Repeat("a", 56), "test", proof{Timestamp: stamp})
		publicStatus(t, err, 401)
	}
}
func TestSettingsMessageUsesUnambiguousUTF8ByteLengths(t *testing.T) {
	b := settingsRequest{proof: proof{Timestamp: 123}, Revision: 4, Title: "é🌕", Description: "first\n6:second", OwnerStakeKey: "stake", OwnerAddress: "address", RoyaltyBPS: 250, Twitter: "qa"}
	message := settingsMessage(strings.Repeat("a", 56), b)
	if !strings.Contains(message, "\n6:é🌕") {
		t.Fatalf("signed Unicode text uses character count instead of bytes: %q", message)
	}
	remaining := strings.TrimPrefix(message, "aggro.settings.v2")
	values := []string{}
	for remaining != "" {
		if !strings.HasPrefix(remaining, "\n") {
			t.Fatalf("missing field delimiter in %q", remaining)
		}
		remaining = remaining[1:]
		colon := strings.IndexByte(remaining, ':')
		if colon < 0 {
			t.Fatal("missing length")
		}
		size, err := strconv.Atoi(remaining[:colon])
		if err != nil || size < 0 || size > len(remaining)-colon-1 {
			t.Fatalf("invalid length: %v", err)
		}
		remaining = remaining[colon+1:]
		values = append(values, remaining[:size])
		remaining = remaining[size:]
	}
	if len(values) != 14 || values[4] != b.Title || values[5] != b.Description {
		t.Fatalf("signed fields ambiguous: %v", values)
	}
	other := b
	other.Title = "é"
	other.Description = "🌕\n" + b.Description
	if settingsMessage(strings.Repeat("a", 56), other) == message {
		t.Fatal("different field boundaries collide")
	}
	other = b
	other.Revision++
	if settingsMessage(strings.Repeat("a", 56), other) == message {
		t.Fatal("revision absent from signed message")
	}
}

func TestSignedSettingsSupportsEnterpriseAndRewardOwners(t *testing.T) {
	for _, enterprise := range []bool{true, false} {
		t.Run(strconv.FormatBool(enterprise), func(t *testing.T) {
			db := integrationDB(t)
			f := newOwnershipFixture(t, db, enterprise)
			f.seedCollection()
			b := f.settings("é🌕 Owner title")
			result, err := f.server.settings(f.settingsRequest(b))
			if err != nil {
				t.Fatal(err)
			}
			doc, ok := result.(store.Document)
			if !ok || store.String(doc, "title") != b.Title || store.Number(doc, "revision") != 1 {
				t.Fatalf("signed settings not persisted: %v", result)
			}
			_, err = f.server.settings(f.settingsRequest(b))
			publicStatus(t, err, 409)
		})
	}
}
func TestSignedSettingsTamperingOwnerChangesAndProtectedFields(t *testing.T) {
	for _, mode := range []string{"tampered-title", "tampered-signature", "tampered-timestamp", "wrong-network-proof", "wrong-signer", "changed-owner", "owner-field", "royalty-field", "expired", "ambiguous-record", "bad-root-quantity", "stale-kupo-owner", "spent-node-record", "missing-policy-record", "node-root-quantity", "node-root-address", "node-root-datum", "node-hash-only-record"} {
		t.Run(mode, func(t *testing.T) {
			db := integrationDB(t)
			f := newOwnershipFixture(t, db, true)
			f.seedCollection()
			b := f.settings("Authorized")
			want := 403
			switch mode {
			case "tampered-title":
				b.Title = "Tampered"
			case "tampered-signature":
				raw, _ := hex.DecodeString(b.Signature)
				raw[len(raw)-1] ^= 1
				b.Signature = hex.EncodeToString(raw)
			case "tampered-timestamp":
				b.Timestamp++
			case "wrong-network-proof":
				preview, err := cardano.FromKeys(keyHash(f.owner), "", "preview")
				if err != nil {
					t.Fatal(err)
				}
				b.proof = signProof(t, settingsMessage(f.policy, b), preview, f.owner, b.Timestamp)
			case "wrong-signer":
				attacker := privateKey(0x66)
				address, _ := cardano.FromKeys(keyHash(attacker), "", "mainnet")
				b.proof = signProof(t, settingsMessage(f.policy, b), address, attacker, b.Timestamp)
			case "changed-owner":
				f.mu.Lock()
				f.owner = privateKey(0x66)
				f.mu.Unlock()
			case "owner-field":
				b.OwnerAddress = f.server.Config.Public.Release.ServiceAddress + "wrong"
				_, address, key := f.ownerDetails()
				b.proof = signProof(t, settingsMessage(f.policy, b), address, key, b.Timestamp)
				want = 409
			case "royalty-field":
				b.RoyaltyBPS = 10000
				_, address, key := f.ownerDetails()
				b.proof = signProof(t, settingsMessage(f.policy, b), address, key, b.Timestamp)
				want = 409
			case "expired":
				b.Timestamp = time.Now().Add(-6 * time.Minute).UnixMilli()
				want = 401
			case "ambiguous-record":
				f.mu.Lock()
				f.duplicateRecord = true
				f.mu.Unlock()
				want = 503
			case "bad-root-quantity":
				f.mu.Lock()
				f.rootQuantity = "2"
				f.mu.Unlock()
				want = 503
			case "stale-kupo-owner":
				f.mu.Lock()
				f.nodeOwner = privateKey(0x66)
				f.mu.Unlock()
			case "spent-node-record":
				f.mu.Lock()
				f.nodeSpent = true
				f.mu.Unlock()
				want = 503
			case "missing-policy-record":
				f.mu.Lock()
				f.registered = false
				f.mu.Unlock()
				want = 503
			case "node-root-quantity":
				f.mu.Lock()
				f.nodeRootQuantity = "2"
				f.mu.Unlock()
				want = 503
			case "node-root-address":
				f.mu.Lock()
				f.nodeRootWrongAddress = true
				f.mu.Unlock()
				want = 503
			case "node-root-datum":
				f.mu.Lock()
				f.nodeBadRootDatum = true
				f.mu.Unlock()
				want = 503
			case "node-hash-only-record":
				f.mu.Lock()
				f.nodeHashOnlyRecord = true
				f.mu.Unlock()
				want = 503
			}
			_, err := f.server.settings(f.settingsRequest(b))
			publicStatus(t, err, want)
			var title string
			var revision int64
			if err = db.Pool.QueryRow(context.Background(), "SELECT body->>'title',cms_revision FROM collections WHERE policy_id=$1", f.policy).Scan(&title, &revision); err != nil || title != "Before" || revision != 0 {
				t.Fatalf("rejected write mutated collection: %q rev=%d error=%v", title, revision, err)
			}
		})
	}
}
func TestConcurrentSettingsOnlyOneRevisionCommits(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	bodies := []settingsRequest{f.settings("First"), f.settings("Second")}
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, b := range bodies {
		wg.Add(1)
		go func(b settingsRequest) {
			defer wg.Done()
			_, err := f.server.settings(f.settingsRequest(b))
			errs <- err
		}(b)
	}
	wg.Wait()
	close(errs)
	success, conflict := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else {
			publicStatus(t, err, 409)
			conflict++
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("revision race success=%d conflict=%d", success, conflict)
	}
	var title string
	var revision int64
	if err := db.Pool.QueryRow(context.Background(), "SELECT title,cms_revision FROM collections WHERE policy_id=$1", f.policy).Scan(&title, &revision); err != nil || revision != 1 || (title != "First" && title != "Second") {
		t.Fatalf("invalid concurrent persistence title=%q revision=%d error=%v", title, revision, err)
	}
}

func TestSignedSettingsSupportsMaximumUTF8TextWithItsProof(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	b := f.settings(strings.Repeat("é", 120))
	b.Description = strings.Repeat("é", 4000)
	_, address, key := f.ownerDetails()
	b.proof = signProof(t, settingsMessage(f.policy, b), address, key, b.Timestamp)
	if !validText(b.Title, 120, false) || !validText(b.Description, 4000, true) {
		t.Fatal("fixture exceeds supported text limits")
	}
	if _, err := f.server.settings(f.settingsRequest(b)); err != nil {
		t.Fatalf("maximum supported UTF-8 text plus required proof rejected (%d request bytes): %v", len(store.JSON(b)), err)
	}
	var description string
	if err := db.Pool.QueryRow(context.Background(), "SELECT description FROM collections WHERE policy_id=$1", f.policy).Scan(&description); err != nil || description != b.Description {
		t.Fatalf("maximum text truncated: length=%d error=%v", len(description), err)
	}
}
func TestApprovedMediaRejectsAnotherPolicyAndPrivateObjectKeys(t *testing.T) {
	db := &store.DB{Pool: testsupport.ObjectDatabase(t)}
	s := Server{DB: db, Config: config.Config{Public: config.Public{APIOrigin: "https://api.aggro.pro"}}}
	p := strings.Repeat("a", 56)
	other := strings.Repeat("b", 56)
	id := strings.Repeat("c", 32)
	if _, err := db.Pool.Exec(context.Background(), "INSERT INTO media(id,content_type,object_bucket,object_key,object_version_id,content_hash,size_bytes) VALUES($1,'image/png','test-media',$2,'opaque-version',repeat('a',64),32)", id, "cardano/"+p+"/logo/"+id); err != nil {
		t.Fatal(err)
	}
	approved := "https://api.aggro.pro/media/" + id
	if !s.approvedMedia(context.Background(), p, approved, "") {
		t.Fatal("same-policy approved public ID rejected")
	}
	for _, test := range []struct{ policy, url string }{{other, approved}, {p, "cardano/" + p + "/logo/" + id}, {p, "gs://private-bucket/cardano/" + p + "/logo/" + id}, {p, "https://api.aggro.pro.evil.example/media/" + id}, {p, approved + "?generation=123"}, {p, "https://api.aggro.pro/media/../" + id}} {
		if s.approvedMedia(context.Background(), test.policy, test.url, "") {
			t.Fatalf("unapproved media accepted: %q %q", test.policy, test.url)
		}
	}
}

// Unchanged logo/banner values must keep saving across the stored-form change:
// a settings form opened while the row held a gateway URL echoes that string,
// and the stored value may since have become an ipfs:// reference (or the
// reverse). No database is needed because equality returns before the lookup.
func TestApprovedMediaAcceptsUnchangedValueInEitherStoredForm(t *testing.T) {
	s := Server{Config: config.Config{Public: config.Public{APIOrigin: "https://api.aggro.pro"}}}
	const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	old := "https://gateway.pinata.cloud/ipfs/" + cid + "/logo%20a.png?filename=logo.png"
	ref := "ipfs://" + cid + "/logo%20a.png?filename=logo.png"
	for name, test := range map[string]struct{ raw, existing string }{
		"old echoed, ref stored": {old, ref}, "ref echoed, old stored": {ref, old},
		"old echoed, old stored": {old, old}, "ref echoed, ref stored": {ref, ref},
		"cleared": {"", ref},
	} {
		if !s.approvedMedia(context.Background(), strings.Repeat("a", 56), test.raw, test.existing) {
			t.Errorf("%s: unchanged value rejected", name)
		}
	}
	// A stored legacy value whose path needs escaping, echoed back by the CMS in
	// its escaped form, is still the unchanged value.
	stored := "https://gateway.pinata.cloud/ipfs/" + cid + "/a (1).png"
	for _, echoed := range []string{"ipfs://" + cid + "/a%20(1).png", "ipfs://" + cid + "/a%20%281%29.png", "ipfs://" + cid + "/a (1).png"} {
		if !s.approvedMedia(context.Background(), strings.Repeat("a", 56), echoed, stored) {
			t.Errorf("unchanged escaped logo rejected: stored %q echoed %q", stored, echoed)
		}
	}
	if s.approvedMedia(context.Background(), strings.Repeat("a", 56), "ipfs://"+cid+"/other.png", old) {
		t.Error("a different IPFS reference must still require uploaded media")
	}
}

func TestSettingsStoresExistingBytesForEchoedSameMedia(t *testing.T) {
	const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	ref := "ipfs://" + cid + "/a (1).png"
	upload := "https://api.aggro.pro/media/" + strings.Repeat("a", 32)
	for _, test := range []struct{ raw, existing, want string }{
		{"https://gateway.pinata.cloud/ipfs/" + cid + "/a (1).png", ref, ref},
		{"ipfs://" + cid + "/a%20(1).png", ref, ref},
		{"https://ipfs.io/ipfs/" + cid + "/a%20(1).png", ref, ref},
		{ref, ref, ref},
		{"", ref, ""},
		{upload, ref, upload},
		{"ipfs://" + cid + "/other.png", ref, "ipfs://" + cid + "/other.png"},
	} {
		if got := storedMedia(test.raw, test.existing); got != test.want {
			t.Errorf("storedMedia(%q, %q) = %q, want %q", test.raw, test.existing, got, test.want)
		}
	}
}

func (f *ownershipFixture) resyncRequest() *http.Request {
	stamp := time.Now().UnixMilli()
	stake, address, key := f.ownerDetails()
	if stake != "" {
		address = stake
	}
	message := strings.Join([]string{"aggro.resync.v2", "cardano", f.policy, strconv.FormatInt(stamp, 10)}, "\n")
	b := signProof(f.t, message, address, key, stamp)
	r := httptest.NewRequest("POST", "https://api.aggro.pro/collections/cardano/"+f.policy+"/resync", bytes.NewReader(store.JSON(b)))
	r.SetPathValue("chain", "cardano")
	r.SetPathValue("policy", f.policy)
	return r
}
func TestResyncOnlyOneEpochQueuesAndDuplicateDoesNotRewind(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	errs := make(chan error, 2)
	requests := []*http.Request{f.resyncRequest(), f.resyncRequest()}
	var wg sync.WaitGroup
	for _, r := range requests {
		wg.Add(1)
		go func(r *http.Request) { defer wg.Done(); _, err := f.server.resync(r); errs <- err }(r)
	}
	wg.Wait()
	close(errs)
	success, conflict := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else {
			publicStatus(t, err, 409)
			conflict++
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("resync race success=%d conflict=%d", success, conflict)
	}
	if _, err := db.Pool.Exec(context.Background(), "UPDATE collections SET catalog_cursor_slot=100 WHERE policy_id=$1", f.policy); err != nil {
		t.Fatal(err)
	}
	_, err := f.server.resync(f.resyncRequest())
	publicStatus(t, err, 409)
	var epoch, cursor int64
	var count int
	if err = db.Pool.QueryRow(context.Background(), "SELECT catalog_epoch,catalog_cursor_slot,(SELECT count(*) FROM indexer_jobs WHERE finished_at IS NULL) FROM collections WHERE policy_id=$1", f.policy).Scan(&epoch, &cursor, &count); err != nil || epoch != 1 || cursor != 100 || count != 2 {
		t.Fatalf("duplicate resync changed progress: epoch=%d cursor=%d jobs=%d error=%v", epoch, cursor, count, err)
	}
}
func TestResyncQueueFailureRollsBackCollectionAndBothJobs(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	if _, err := db.Pool.Exec(context.Background(), `CREATE FUNCTION application.qa_reject_market_queue() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.queue='market-indexer' THEN RAISE EXCEPTION 'private queue failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER qa_reject_market_queue BEFORE INSERT ON indexer_jobs FOR EACH ROW EXECUTE FUNCTION application.qa_reject_market_queue()`); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.server.wrap(f.server.resync, 0)(w, f.resyncRequest())
	if w.Code != 503 || strings.Contains(w.Body.String(), "private queue") {
		t.Fatalf("queue failure response: %d %s", w.Code, w.Body.String())
	}
	var epoch int64
	var status string
	var count int
	if err := db.Pool.QueryRow(context.Background(), "SELECT catalog_epoch,sync_status,(SELECT count(*) FROM indexer_jobs) FROM collections WHERE policy_id=$1", f.policy).Scan(&epoch, &status, &count); err != nil || epoch != 0 || status != "complete" || count != 0 {
		t.Fatalf("queue failure committed partial rewind: epoch=%d status=%q jobs=%d error=%v", epoch, status, count, err)
	}
}
func TestResyncSupersedesOldChainFailuresAndResetsGapState(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, "UPDATE collections SET catalog_gap_parked=true,catalog_etag='old',catalog_retryable_errors=1,body=body||jsonb_build_object('catalogGapParked',true,'catalogRetryableErrors',1,'catalogEtag','old') WHERE policy_id=$1", f.policy); err != nil {
		t.Fatal(err)
	}
	for _, pipeline := range []string{"chain", "market"} {
		if _, err := db.Pool.Exec(ctx, "INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,policy_id,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano',$1,'policy_window',$1,$2,'qa-old-failure',true,1,1,1,'{}')", pipeline, f.policy); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.server.resync(f.resyncRequest()); err != nil {
		t.Fatal(err)
	}
	var oldChain, oldMarket int
	var reset bool
	if err := db.Pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM index_sync_failures WHERE pipeline='chain' AND policy_id=$1 AND retryable AND resolved_at IS NULL),(SELECT count(*) FROM index_sync_failures WHERE pipeline='market' AND policy_id=$1 AND retryable AND resolved_at IS NULL),NOT COALESCE(catalog_gap_parked,false) AND catalog_etag IS NULL AND COALESCE(catalog_retryable_errors,0)=0 AND NOT(body ? 'catalogEtag') AND COALESCE((body->>'catalogRetryableErrors')::int,0)=0 AND NOT COALESCE((body->>'catalogGapParked')::bool,false) FROM collections WHERE policy_id=$1", f.policy).Scan(&oldChain, &oldMarket, &reset); err != nil || oldChain != 0 || oldMarket != 1 || !reset {
		t.Fatalf("resync retained old chain blockers or altered market failures: chain=%d market=%d reset=%v error=%v", oldChain, oldMarket, reset, err)
	}
}

type uploadStorage struct {
	writes   int
	key      string
	writeErr error
}

func (o *uploadStorage) Write(_ context.Context, key string, b []byte, _ string) (objectstore.Locator, error) {
	o.writes++
	o.key = key
	h := sha256.Sum256(b)
	return objectstore.Locator{Bucket: "test-media", Key: key, VersionID: "opaque-s3-version", SHA256: hex.EncodeToString(h[:]), Size: int64(len(b))}, o.writeErr
}
func (o *uploadStorage) Read(context.Context, objectstore.Locator) (io.ReadCloser, error) {
	return nil, errors.New("not used")
}
func uploadBytes() []byte {
	return append([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, bytes.Repeat([]byte{0}, 24)...)
}
func (f *ownershipFixture) uploadRequest(data []byte, mode string) *http.Request {
	f.t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="file"; filename="qa.png"`)
	header.Set("Content-Type", "image/png")
	if mode == "mime" {
		header.Set("Content-Type", "image/jpeg")
	}
	part, err := writer.CreatePart(header)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		f.t.Fatal(err)
	}
	if mode == "two-files" {
		part, err = writer.CreateFormFile("file", "second.png")
		if err != nil {
			f.t.Fatal(err)
		}
		part.Write(data)
	}
	if err = writer.Close(); err != nil {
		f.t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "https://api.aggro.pro/media/upload", bytes.NewReader(body.Bytes()))
	r.Header.Set("Content-Type", writer.FormDataContentType())
	stamp := time.Now().UnixMilli()
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if mode == "hash" {
		hash = strings.Repeat("0", 64)
	}
	stake, address, key := f.ownerDetails()
	if stake != "" {
		address = stake
	}
	message := strings.Join([]string{"aggro.upload.v1", "cardano", f.policy, "logo", hash, strconv.FormatInt(stamp, 10)}, "\n")
	b := signProof(f.t, message, address, key, stamp)
	r.Header.Set("X-Upload-Chain", "cardano")
	r.Header.Set("X-Upload-Policy", f.policy)
	r.Header.Set("X-Upload-Kind", "logo")
	r.Header.Set("X-Upload-Hash", hash)
	r.Header.Set("X-Upload-Timestamp", strconv.FormatInt(stamp, 10))
	r.Header.Set("X-Upload-Signature", b.Signature)
	r.Header.Set("X-Upload-Key", b.Key)
	if mode == "tampered-kind" {
		r.Header.Set("X-Upload-Kind", "banner")
	}
	return r
}
func TestSignedUploadRejectsTamperingBeforeStorageAndCommitsApprovedID(t *testing.T) {
	for _, mode := range []string{"valid", "hash", "mime", "two-files", "tampered-kind", "oversize", "storage-error", "database-error"} {
		t.Run(mode, func(t *testing.T) {
			db := &store.DB{Pool: testsupport.ObjectDatabase(t)}
			f := newOwnershipFixture(t, db, true)
			objects := &uploadStorage{}
			f.server.Media.Objects = objects
			data := uploadBytes()
			if mode == "oversize" {
				data = append(data, make([]byte, 1500001-len(data))...)
			}
			if mode == "storage-error" {
				objects.writeErr = errors.New("private bucket details")
			}
			if mode == "database-error" {
				if _, err := db.Pool.Exec(context.Background(), `CREATE FUNCTION application.qa_reject_upload() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'private database error'; END $$; CREATE TRIGGER qa_reject_upload BEFORE INSERT ON media FOR EACH ROW EXECUTE FUNCTION application.qa_reject_upload()`); err != nil {
					t.Fatal(err)
				}
			}
			result, err := f.server.upload(f.uploadRequest(data, mode))
			var count int
			if e := db.Pool.QueryRow(context.Background(), "SELECT count(*) FROM media").Scan(&count); e != nil {
				t.Fatal(e)
			}
			if mode == "valid" {
				if err != nil {
					t.Fatal(err)
				}
				doc := result.(store.Document)
				id := store.String(doc, "id")
				if len(id) != 32 || store.String(doc, "url") != "https://api.aggro.pro/media/"+id || count != 1 || objects.writes != 1 || strings.Contains(store.String(doc, "url"), f.policy) {
					t.Fatalf("upload did not commit private object/public ID: %v count=%d writes=%d", result, count, objects.writes)
				}
				return
			}
			want := 400
			if mode == "tampered-kind" {
				want = 403
			}
			if mode == "storage-error" || mode == "database-error" {
				want = 503
			}
			publicStatus(t, err, want)
			if count != 0 || result != nil {
				t.Fatalf("failed upload published metadata: result=%v count=%d", result, count)
			}
			if mode != "storage-error" && mode != "database-error" && objects.writes != 0 {
				t.Fatalf("invalid upload reached storage: %d", objects.writes)
			}
			if mode == "database-error" && objects.writes != 1 {
				t.Fatal("ambiguous SQL response did not retain immutable version")
			}
			if strings.Contains(err.Error(), "private ") {
				t.Fatalf("upload leaked storage/database details: %v", err)
			}
		})
	}
}

// Use the fresh baseline service group. SET
// ROLE on every test connection exercises effective SQL privileges without
// changing a pre-existing role's password or needing deployment credentials.
func limitedAPIDB(t *testing.T, admin *store.DB) *store.DB {
	t.Helper()
	ctx := context.Background()
	pc := admin.Pool.Config()
	pc.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE aggro_render_api")
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var name string
	var superuser, createRole bool
	if err = pool.QueryRow(ctx, "SELECT current_user,rolsuper,rolcreaterole FROM pg_roles WHERE rolname=current_user").Scan(&name, &superuser, &createRole); err != nil || name != "aggro_render_api" || superuser || createRole {
		t.Fatalf("unsafe service role name=%q superuser=%v createrole=%v error=%v", name, superuser, createRole, err)
	}
	return &store.DB{Pool: pool}
}
func TestSignedWritesRunWithProductionAPIGrants(t *testing.T) {
	admin := integrationDB(t)
	apiDB := limitedAPIDB(t, admin)
	f := newOwnershipFixture(t, admin, true)
	f.seedCollection()
	f.server.DB = apiDB
	f.server.Media.DB = apiDB
	objects := &uploadStorage{}
	f.server.Media.Objects = objects
	if _, err := f.server.settings(f.settingsRequest(f.settings("Scoped owner title"))); err != nil {
		t.Fatalf("limited API settings: %v", err)
	}
	if _, err := f.server.upload(f.uploadRequest(uploadBytes(), "valid")); err != nil {
		t.Fatalf("limited API media: %v", err)
	}
	if _, err := f.server.resync(f.resyncRequest()); err != nil {
		t.Fatalf("limited API resync: %v", err)
	}
	var revision, epoch int64
	var mediaCount, jobs int
	if err := admin.Pool.QueryRow(context.Background(), "SELECT cms_revision,catalog_epoch,(SELECT count(*) FROM media),(SELECT count(*) FROM indexer_jobs) FROM collections WHERE policy_id=$1", f.policy).Scan(&revision, &epoch, &mediaCount, &jobs); err != nil || revision != 1 || epoch != 1 || mediaCount != 1 || jobs != 2 {
		t.Fatalf("limited API persistence mismatch revision=%d epoch=%d media=%d jobs=%d error=%v", revision, epoch, mediaCount, jobs, err)
	}
	for _, sql := range []string{"UPDATE operations.database_identity SET sha256='forged'", "UPDATE collections SET owner_address='forged'", "DELETE FROM collections"} {
		_, err := apiDB.Pool.Exec(context.Background(), sql)
		var denied *pgconn.PgError
		if !errors.As(err, &denied) || denied.Code != "42501" {
			t.Fatalf("API role boundary did not reject %q with insufficient privilege: %v", sql, err)
		}
	}
}
