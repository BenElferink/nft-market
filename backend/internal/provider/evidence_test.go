package provider

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"golang.org/x/crypto/blake2b"
)

func TestEvidenceReaderRetainsNoncanonicalDatumAndFailsClosed(t *testing.T) {
	raw, _ := hex.DecodeString("d8799f1801ff")
	sum := blake2b.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/datums/"+hash {
			t.Error("unexpected evidence request", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]string{"datum": hex.EncodeToString(raw)})
	}))
	defer srv.Close()
	c := New(config.Config{Public: config.Public{Network: "mainnet"}, KupoURL: srv.URL})
	var reader evidence.Reader = c
	key := evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: hash}
	p, err := reader.ReadEvidence(context.Background(), key)
	if err != nil || !bytes.Equal(p.CBOR, raw) {
		t.Fatal("provider normalized preimage", err)
	}
	b, _ := json.Marshal(p)
	var restored evidence.Payload
	if json.Unmarshal(b, &restored) != nil || restored.Verify() != nil || !bytes.Equal(restored.CBOR, raw) {
		t.Fatal("evidence transport changed preimage")
	}
	p.CBOR[0] = 0
	again, err := reader.ReadEvidence(context.Background(), key)
	if err != nil || !bytes.Equal(again.CBOR, raw) || calls != 1 {
		t.Fatal("evidence mutated provider cache", err, calls)
	}
	key.Network = "preprod"
	if _, err = reader.ReadEvidence(context.Background(), key); err == nil {
		t.Fatal("cross-network read admitted")
	}
	key.Network = "mainnet"
	key.Kind = evidence.Transaction
	if _, err = reader.ReadEvidence(context.Background(), key); !errors.Is(err, evidence.ErrUnavailable) {
		t.Fatal("missing original became reconstructed evidence", err)
	}
	key.Kind = evidence.Datum
	key.Hash = strings.Repeat("z", 64)
	if _, err = reader.ReadEvidence(context.Background(), key); err == nil || calls != 1 {
		t.Fatal("bad identity reached provider", err, calls)
	}
	empty := New(config.Config{Public: config.Public{Network: "mainnet"}})
	key.Hash = hash
	if _, err = empty.ReadEvidence(context.Background(), key); !errors.Is(err, evidence.ErrUnavailable) {
		t.Fatal("unknown datum became empty success", err)
	}
}
