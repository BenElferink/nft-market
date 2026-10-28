package loadqualification

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/archive/archivetest"
	"github.com/benelferink/nft-market/backend/internal/evidence"
)

type mixedReadRepository map[evidence.Key]archive.Stored

func (m mixedReadRepository) Lookup(_ context.Context, k evidence.Key) (archive.Stored, error) {
	v, ok := m[k]
	if !ok {
		return archive.Stored{}, evidence.ErrUnavailable
	}
	return v, nil
}
func (mixedReadRepository) Claim(context.Context) (*archive.Batch, error) {
	return nil, errors.New("read-only local test")
}
func (mixedReadRepository) Complete(context.Context, archive.Batch, archive.Manifest, []byte, string, archive.Object) error {
	return errors.New("read-only local test")
}
func (mixedReadRepository) Fail(context.Context, archive.Batch, string) error {
	return errors.New("read-only local test")
}

func TestMixedArchiveUsesRealReaderOriginalBytesAndUnknownIntegrity(t *testing.T) {
	ctx := context.Background()
	payloads, err := mixedArchivePayloads()
	if err != nil || len(payloads) != 8 {
		t.Fatal("fixed archive originals unavailable")
	}
	policy := archive.Policy{Bucket: "private-local-mixed-fixture", Prefix: "evidence/", Network: "mainnet"}
	records := make([]archive.Record, 8)
	for i, p := range payloads {
		records[i] = archive.Record{ID: int64(i + 1), Payload: p, Context: archive.Context{Reason: "history", BlockSlot: 100, TransactionID: p.Key.Hash, Outref: p.Key.Hash + "#0", ObservedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}
	}
	pack, manifest, err := archive.BuildPack(policy, records)
	if err != nil {
		t.Fatal(err)
	}
	objects := &archivetest.Memory{}
	obj, err := objects.Create(ctx, manifest.Bucket, manifest.Object, pack)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Generation = obj.Generation
	body, err := archive.EncodeManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	hash := archive.Digest(body)
	repository := mixedReadRepository{}
	for i, p := range payloads {
		loc, err := manifest.Locator(p.Key, hash)
		if err != nil {
			t.Fatal(err)
		}
		metadata := p
		metadata.CBOR = nil
		repository[p.Key] = archive.Stored{Payload: metadata, Context: records[i].Context, Locator: &loc, Manifest: body}
	}
	reader := archive.Reader{Repository: repository, Objects: objects, Policy: policy}
	for _, p := range payloads {
		got, err := reader.ReadEvidence(ctx, p.Key)
		if err != nil || !exactPayload(p, got) {
			t.Fatal("genuine cold reader changed original bytes")
		}
		got.CBOR[0] ^= 0xff
		if exactPayload(p, got) {
			t.Fatal("mutated original bytes accepted")
		}
	}
	missing := evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: strings.Repeat("f", 64)}
	if _, err = reader.ReadEvidence(ctx, missing); !errors.Is(err, evidence.ErrUnavailable) {
		t.Fatal("missing original promoted to empty evidence")
	}
	objects.Corrupt(manifest.Bucket, manifest.Object)
	if _, err = reader.ReadEvidence(ctx, payloads[0].Key); err == nil {
		t.Fatal("corrupted immutable object accepted")
	}
	objects.Corrupt(manifest.Bucket, manifest.Object)
	if got, err := reader.ReadEvidence(ctx, payloads[0].Key); err != nil || !exactPayload(payloads[0], got) {
		t.Fatal("exact local object repair changed bytes")
	}
	wrong := payloads[0].Key
	wrong.Network = "preview"
	if _, err = reader.ReadEvidence(ctx, wrong); err == nil {
		t.Fatal("different-network evidence accepted")
	}
	for _, raw := range [][]byte{nil, {}} {
		if _, err = evidence.Capture(payloads[0].Key, raw, payloads[0].Provenance); err == nil {
			t.Fatal("empty original evidence accepted")
		}
	}
	if payloads[0].CBOR[0] != 0x18 || payloads[0].CBOR[1] != 0x10 || payloads[4].Key.Kind != evidence.TransactionBody {
		t.Fatal("explicit original fixture identities changed")
	}
}
