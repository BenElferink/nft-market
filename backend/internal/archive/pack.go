package archive

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/evidence"
)

func BuildPack(policy Policy, records []Record) ([]byte, Manifest, error) {
	if err := policy.Validate(); err != nil {
		return nil, Manifest{}, err
	}
	if len(records) == 0 || len(records) > MaxRecords {
		return nil, Manifest{}, errors.New("invalid archive batch size")
	}
	m := Manifest{SchemaVersion: evidence.SchemaVersion, Compression: "gzip", Bucket: policy.Bucket}
	var pack bytes.Buffer
	seen := map[evidence.Key]bool{}
	for _, r := range records {
		if err := r.Payload.Verify(); err != nil {
			return nil, Manifest{}, err
		}
		if err := r.Context.Validate(); err != nil {
			return nil, Manifest{}, err
		}
		if r.Payload.Key.Network != policy.Network || seen[r.Payload.Key] {
			return nil, Manifest{}, errors.New("archive network or duplicate identity")
		}
		seen[r.Payload.Key] = true
		if uint64(len(r.Payload.CBOR)) > evidence.MaxPackBytes-m.UncompressedLength {
			return nil, Manifest{}, errors.New("archive pack exceeds uncompressed limit")
		}
		var record bytes.Buffer
		zw := gzip.NewWriter(&record)
		if _, err := zw.Write(r.Payload.CBOR); err != nil {
			return nil, Manifest{}, err
		}
		if err := zw.Close(); err != nil {
			return nil, Manifest{}, err
		}
		if record.Len() > MaxRangeBytes || pack.Len()+record.Len() > MaxObjectBytes {
			return nil, Manifest{}, errors.New("archive compressed limit")
		}
		m.Entries = append(m.Entries, Entry{Key: r.Payload.Key, Provenance: r.Payload.Provenance, Context: r.Context, Offset: uint64(pack.Len()), Length: uint64(record.Len()), UncompressedLength: uint64(len(r.Payload.CBOR)), SHA256: r.Payload.SHA256, CompressedSHA256: Digest(record.Bytes())})
		m.UncompressedLength += uint64(len(r.Payload.CBOR))
		pack.Write(record.Bytes())
	}
	m.CompressedLength = uint64(pack.Len())
	m.PackSHA256 = Digest(pack.Bytes())
	// Bind metadata as well as bytes into the name. Two independently observed
	// origins can contain identical bytes without sharing the same manifest.
	identity, _ := json.Marshal(m)
	m.Object = policy.Prefix + "packs/" + Digest(identity) + ".gzpack"
	return pack.Bytes(), m, nil
}

func EncodeManifest(m Manifest) ([]byte, error) {
	b, err := json.Marshal(m)
	if err == nil && len(b) > MaxManifestBytes {
		err = errors.New("archive manifest exceeds limit")
	}
	return b, err
}
func ParseManifest(policy Policy, b []byte, digest string) (Manifest, error) {
	var m Manifest
	if len(b) == 0 || len(b) > MaxManifestBytes || !hashPattern.MatchString(digest) || Digest(b) != digest {
		return m, errors.New("archive manifest checksum or size")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return m, errors.New("invalid archive manifest")
	}
	if d.Decode(new(any)) != io.EOF {
		return m, errors.New("trailing archive manifest")
	}
	canonical, err := EncodeManifest(m)
	if err != nil || !bytes.Equal(canonical, b) {
		return m, errors.New("noncanonical archive manifest")
	}
	if err = policy.Object(m.Bucket, m.Object); err != nil {
		return m, err
	}
	if m.SchemaVersion != evidence.SchemaVersion || m.Compression != "gzip" || !validGeneration(m.Generation) || !hashPattern.MatchString(m.PackSHA256) || len(m.Entries) == 0 || len(m.Entries) > MaxRecords || m.UncompressedLength == 0 || m.UncompressedLength > evidence.MaxPackBytes || m.CompressedLength == 0 || m.CompressedLength > MaxObjectBytes {
		return m, errors.New("invalid archive manifest bounds")
	}
	var offset, total uint64
	seen := map[evidence.Key]bool{}
	for _, e := range m.Entries {
		if e.Key.Validate() != nil || e.Key.Network != policy.Network || seen[e.Key] || e.Context.Validate() != nil || !hashPattern.MatchString(e.SHA256) || !hashPattern.MatchString(e.CompressedSHA256) || e.Offset != offset || e.Length == 0 || e.Length > MaxRangeBytes || e.UncompressedLength == 0 || e.UncompressedLength > evidence.MaxPayloadBytes || offset > math.MaxUint64-e.Length || offset+e.Length > m.CompressedLength || total > evidence.MaxPackBytes-e.UncompressedLength {
			return m, errors.New("invalid archive record bounds or identity")
		}
		seen[e.Key] = true
		offset += e.Length
		total += e.UncompressedLength
	}
	if offset != m.CompressedLength || total != m.UncompressedLength {
		return m, errors.New("archive manifest extent mismatch")
	}
	return m, nil
}
func (m Manifest) Locator(key evidence.Key, digest string) (evidence.Locator, error) {
	for _, e := range m.Entries {
		if e.Key == key {
			return evidence.Locator{SchemaVersion: m.SchemaVersion, Compression: m.Compression, Key: e.Key, Provenance: e.Provenance, Bucket: m.Bucket, Object: m.Object, Generation: m.Generation, Offset: e.Offset, Length: e.Length, UncompressedLength: e.UncompressedLength, SHA256: e.SHA256, ManifestSHA256: digest}, nil
		}
	}
	return evidence.Locator{}, evidence.ErrUnavailable
}
func readRecord(m Manifest, loc evidence.Locator, compressed []byte) (evidence.Payload, error) {
	var entry *Entry
	for i := range m.Entries {
		e := &m.Entries[i]
		if e.Key == loc.Key {
			entry = e
			break
		}
	}
	expected, err := m.Locator(loc.Key, loc.ManifestSHA256)
	if err != nil || !reflect.DeepEqual(expected, loc) || entry == nil {
		return evidence.Payload{}, errors.New("archive locator identity mismatch")
	}
	if uint64(len(compressed)) != loc.Length || Digest(compressed) != entry.CompressedSHA256 {
		return evidence.Payload{}, errors.New("archive range checksum mismatch")
	}
	input := bytes.NewReader(compressed)
	zr, err := gzip.NewReader(input)
	if err != nil {
		return evidence.Payload{}, errors.New("invalid archive compression")
	}
	zr.Multistream(false)
	raw, err := io.ReadAll(io.LimitReader(zr, int64(loc.UncompressedLength)+1))
	closeErr := zr.Close()
	if err != nil || closeErr != nil || input.Len() != 0 || uint64(len(raw)) != loc.UncompressedLength {
		return evidence.Payload{}, errors.New("archive decompression bound or checksum")
	}
	p := evidence.Payload{SchemaVersion: m.SchemaVersion, Key: entry.Key, Provenance: entry.Provenance, CBOR: raw, SHA256: entry.SHA256}
	if err = p.Verify(); err != nil {
		return evidence.Payload{}, err
	}
	return p, nil
}
