package archive_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/archive/archivetest"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"golang.org/x/crypto/blake2b"
)

var policy = archive.Policy{Bucket: "private-evidence-test", Prefix: "evidence/", Network: "mainnet"}

func fixture(t *testing.T, raw []byte) archive.Record {
	t.Helper()
	hash := blake2b.Sum256(raw)
	p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: hex.EncodeToString(hash[:])}, raw, evidence.Provenance{Source: "original-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	return archive.Record{ID: 1, Payload: p, Context: archive.Context{Reason: "history", BlockSlot: 42, TransactionID: strings.Repeat("a", 64), Outref: strings.Repeat("a", 64) + "#0", ObservedAt: time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)}}
}

type repo struct {
	archive.Repository
	batch                    *archive.Batch
	stored                   archive.Stored
	completeCalls, failCalls int
	failCommit               bool
}

func (r *repo) Claim(context.Context) (*archive.Batch, error) { return r.batch, nil }
func (r *repo) Complete(_ context.Context, b archive.Batch, m archive.Manifest, raw []byte, _ string, _ archive.Object) error {
	r.completeCalls++
	if r.failCommit {
		return errors.New("fixture crash before SQL commit")
	}
	loc, _ := m.Locator(b.Records[0].Payload.Key, archive.Digest(raw))
	p := b.Records[0].Payload
	p.CBOR = nil
	r.stored = archive.Stored{Payload: p, Context: b.Records[0].Context, Locator: &loc, Manifest: raw}
	return nil
}
func (r *repo) Fail(context.Context, archive.Batch, string) error            { r.failCalls++; return nil }
func (r *repo) Lookup(context.Context, evidence.Key) (archive.Stored, error) { return r.stored, nil }
func archived(t *testing.T, record archive.Record) (*repo, *archivetest.Memory, archive.Reader) {
	t.Helper()
	r := &repo{batch: &archive.Batch{ID: "test", Token: 1, Records: []archive.Record{record}}}
	objects := &archivetest.Memory{}
	if done, err := (archive.Worker{Repository: r, Objects: objects, Policy: policy}).RunOnce(context.Background()); err != nil || !done {
		t.Fatal(done, err)
	}
	return r, objects, archive.Reader{Repository: r, Objects: objects, Policy: policy}
}
func TestOriginalBytesAndProvenanceRangeRoundTrip(t *testing.T) {
	record := fixture(t, []byte{0x18, 0x01}) // original noncanonical integer encoding
	r, objects, reader := archived(t, record)
	got, err := reader.ReadEvidence(context.Background(), record.Payload.Key)
	if err != nil || !bytes.Equal(got.CBOR, record.Payload.CBOR) || got.Provenance.Source != record.Payload.Provenance.Source {
		t.Fatal(got, err)
	}
	got.CBOR[0] = 0xff
	again, err := reader.ReadEvidence(context.Background(), record.Payload.Key)
	if err != nil || !bytes.Equal(again.CBOR, record.Payload.CBOR) {
		t.Fatal("mutable return", err)
	}
	if objects.Count() != 2 || r.completeCalls != 1 {
		t.Fatal("pack/manifest missing")
	}
}
func TestCrashRecoveryAndDuplicateDelivery(t *testing.T) {
	for _, phase := range []string{"before-upload", "before-manifest-commit"} {
		t.Run(phase, func(t *testing.T) {
			record := fixture(t, []byte{0x18, 0x01})
			r := &repo{batch: &archive.Batch{ID: "durable", Token: 1, Records: []archive.Record{record}}}
			objects := &archivetest.Memory{FailCreate: phase == "before-upload"}
			r.failCommit = phase == "before-manifest-commit"
			w := archive.Worker{Repository: r, Objects: objects, Policy: policy}
			if _, err := w.RunOnce(context.Background()); err == nil || r.stored.Locator != nil {
				t.Fatal("failed delivery verified", err)
			}
			objects.FailCreate = false
			r.failCommit = false
			if _, err := w.RunOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := w.RunOnce(context.Background()); err != nil {
				t.Fatal(err)
			}
			if objects.Count() != 2 {
				t.Fatal("duplicate immutable objects", objects.Count())
			}
			if _, err := (archive.Reader{Repository: r, Objects: objects, Policy: policy}).ReadEvidence(context.Background(), record.Payload.Key); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestVerifiedReadFailsClosedForObjectAndIdentityFaults(t *testing.T) {
	for _, fault := range []string{"missing", "corrupt", "partial", "generation", "offset-overflow", "manifest", "provenance", "network", "bucket"} {
		t.Run(fault, func(t *testing.T) {
			record := fixture(t, []byte{0x18, 0x01})
			r, objects, reader := archived(t, record)
			switch fault {
			case "missing":
				objects.Remove(policy.Bucket, r.stored.Locator.Object)
			case "corrupt":
				objects.Corrupt(policy.Bucket, r.stored.Locator.Object)
			case "partial":
				objects.PartialRead = true
			case "generation":
				objects.WrongGeneration = true
			case "offset-overflow":
				r.stored.Locator.Offset = math.MaxUint64
			case "manifest":
				r.stored.Manifest[0] ^= 1
			case "provenance":
				r.stored.Payload.Provenance.Source = "other-source"
			case "network":
				r.stored.Locator.Key.Network = "preview"
			case "bucket":
				r.stored.Locator.Bucket = "outside-allowlist"
			}
			if p, err := reader.ReadEvidence(context.Background(), record.Payload.Key); err == nil || len(p.CBOR) != 0 {
				t.Fatal("fault returned evidence", p, err)
			}
		})
	}
}
func TestPackAndManifestBounds(t *testing.T) {
	r := fixture(t, bytes.Repeat([]byte{0}, evidence.MaxPayloadBytes))
	records := []archive.Record{r, r, r}
	for i := range records {
		records[i].Payload.Key.Hash = strings.Repeat(string(rune('a'+i)), 64)
	}
	if _, _, err := archive.BuildPack(policy, records); err == nil {
		t.Fatal("oversized pack accepted")
	}
	r = fixture(t, []byte{1})
	records = []archive.Record{r, r}
	if _, _, err := archive.BuildPack(policy, records); err == nil {
		t.Fatal("duplicate key accepted")
	}
	for _, prefix := range []string{"../", "/absolute/", "x/../", "https://elsewhere/", "x\\y/"} {
		bad := policy
		bad.Prefix = prefix
		if bad.Validate() == nil {
			t.Fatal("unsafe prefix", prefix)
		}
	}
}
func TestDecompressionBudgetRejectsBombAndTrailingMembers(t *testing.T) {
	for _, fault := range []string{"bomb", "extra-member", "truncated"} {
		t.Run(fault, func(t *testing.T) {
			record := fixture(t, []byte{1})
			r, objects, reader := archived(t, record)
			var m archive.Manifest
			m, err := archive.ParseManifest(policy, r.stored.Manifest, r.stored.Locator.ManifestSHA256)
			if err != nil {
				t.Fatal(err)
			}
			var compressed bytes.Buffer
			gz := gzip.NewWriter(&compressed)
			raw := []byte{1}
			if fault == "bomb" {
				raw = bytes.Repeat([]byte{1}, 1<<20)
			}
			_, _ = gz.Write(raw)
			_ = gz.Close()
			b := compressed.Bytes()
			if fault == "extra-member" {
				b = append(append([]byte{}, b...), b...)
			}
			if fault == "truncated" {
				b = b[:len(b)-2]
			}
			obj, err := objects.Create(context.Background(), policy.Bucket, policy.Prefix+"packs/altered", b)
			if err != nil {
				t.Fatal(err)
			}
			m.Object = policy.Prefix + "packs/altered"
			m.Generation = obj.Generation
			m.CompressedLength = uint64(len(b))
			m.PackSHA256 = archive.Digest(b)
			m.Entries[0].Length = uint64(len(b))
			m.Entries[0].CompressedSHA256 = archive.Digest(b)
			body, _ := archive.EncodeManifest(m)
			loc, _ := m.Locator(record.Payload.Key, archive.Digest(body))
			r.stored.Manifest = body
			r.stored.Locator = &loc
			if p, err := reader.ReadEvidence(context.Background(), record.Payload.Key); err == nil || p.CBOR != nil {
				t.Fatal("malformed compressed payload accepted", err)
			}
		})
	}
}

func TestWorkerNeverVerifiesPartialOrConflictingObject(t *testing.T) {
	for _, fault := range []string{"partial", "generation", "existing-corrupt", "existing-short"} {
		t.Run(fault, func(t *testing.T) {
			record := fixture(t, []byte{0x18, 0x01})
			r := &repo{batch: &archive.Batch{ID: "delivery", Token: 1, Records: []archive.Record{record}}}
			objects := &archivetest.Memory{}
			if fault == "partial" {
				objects.PartialRead = true
			}
			if fault == "generation" {
				objects.WrongGeneration = true
			}
			if fault == "existing-corrupt" || fault == "existing-short" {
				raw, m, err := archive.BuildPack(policy, r.batch.Records)
				if err != nil {
					t.Fatal(err)
				}
				if fault == "existing-short" {
					raw = raw[:len(raw)-1]
				} else {
					raw[0] ^= 0xff
				}
				if _, err = objects.Create(context.Background(), m.Bucket, m.Object, raw); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := (archive.Worker{Repository: r, Objects: objects, Policy: policy}).RunOnce(context.Background()); err == nil || r.completeCalls != 0 || r.stored.Locator != nil {
				t.Fatal("invalid object verified", err, r.completeCalls)
			}
		})
	}
}
