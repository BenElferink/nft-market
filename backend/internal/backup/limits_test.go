package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

func boundRef(i int) objectstore.Locator {
	id := fmt.Sprintf("%064x", i)
	return objectstore.Locator{Bucket: "aggro-evidence-000000000000-us-east-2", Key: "evidence/manifests/" + id + ".json", VersionID: id[32:], SHA256: id, Size: 45000}
}

// The v1 reader bounds still hold the longest locators the writers produce.
func TestLongestWriterLocatorsFitManifest(t *testing.T) {
	bucket, hash := strings.Repeat("b", 63), strings.Repeat("a", 64)
	for _, l := range []objectstore.Locator{
		{Bucket: bucket, Key: "cardano/" + strings.Repeat("a", 56) + "/banner/" + strings.Repeat("a", 32), VersionID: strings.Repeat("v", 32), SHA256: hash, Size: 5000000},
		{Bucket: bucket, Key: "evidence/packs/" + hash + ".gzpack", VersionID: strings.Repeat("v", 32), SHA256: hash, Size: objectstore.MaxUploadBytes},
		{Bucket: bucket, Key: "evidence/manifests/" + hash + ".json", VersionID: strings.Repeat("v", 32), SHA256: hash, Size: 262144},
	} {
		b, _ := json.Marshal(l)
		t.Logf("bytes per reference %d", len(b)+1)
		const overhead = 1024 + (MaxDumpBytes/ChunkBytes+1)*512
		if l.Validate() != nil || int64(maxReferences*(len(b)+1))+overhead > MaxManifestBytes {
			t.Fatal("reference bound exceeds manifest bound", len(b)+1)
		}
	}
}

func TestManifestBounds(t *testing.T) {
	ctx, objects := context.Background(), &memoryObjects{}
	part, _ := objects.PutBytes(ctx, "database/day/id/part-000000.dump", []byte("sql"), "")
	m := Manifest{Version: 1, ID: "c09e5322-5483-476f-a719-fd177811db66", DatabaseIdentity: baseline.Identity, SchemaChecksum: strings.Repeat("a", 64), SnapshotAt: time.Now(), Format: "postgresql-18-custom", DumpSHA256: part.SHA256, DumpBytes: part.Size, Chunks: []objectstore.Locator{part}}
	for i := range maxReferences {
		m.References = append(m.References, boundRef(i))
	}
	put := func(raw []byte) objectstore.Locator {
		l, _ := objects.PutBytes(ctx, "database/day/id/manifest.json", raw, "")
		return l
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) <= 32<<20 || len(raw) > MaxManifestBytes {
		t.Fatal("fixture size", len(raw), err)
	}
	padded := append(raw, bytes.Repeat([]byte(" "), MaxManifestBytes-len(raw))...)
	file, err := Reconstruct(ctx, objects, put(padded))
	if err != nil {
		t.Fatal("manifest at both bounds refused", err)
	}
	file.Close()
	os.Remove(file.Name())
	if _, err = readManifest(ctx, objects, put(append(padded, ' '))); err == nil || err.Error() != "invalid backup manifest locator" {
		t.Fatal("byte above bound accepted", err)
	}
	m.References = append(m.References, boundRef(maxReferences))
	raw, _ = json.Marshal(m)
	if _, err = readManifest(ctx, objects, put(raw)); err == nil || err.Error() != "invalid backup manifest" {
		t.Fatal("count above bound accepted", err)
	}
}
