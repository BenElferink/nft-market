package mediadelivery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

const sampleCID = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"

func TestMediaDeliveryCapturedParserParity(t *testing.T) {
	b, err := os.ReadFile("../../testdata/parity/media-delivery.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Source, CID, Path string }
	if err = json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		t.Run(test.Source, func(t *testing.T) {
			cid, path, ok := Parse(test.Source)
			if ok != (test.CID != "") || cid != test.CID || path != test.Path {
				t.Fatalf("got %q %q %v", cid, path, ok)
			}
		})
	}
}

func TestParseImmutableIPFSIdentity(t *testing.T) {
	for _, raw := range []string{"ipfs://" + sampleCID, "ipfs://ipfs/" + sampleCID, "IPFS://" + sampleCID, "ipfs/" + sampleCID, sampleCID, "https://gateway.pinata.cloud/ipfs/" + sampleCID, "https://gateway.pinata.cloud/ipfs/" + sampleCID + "?filename=art.png"} {
		cid, path, ok := Parse(raw)
		if !ok || cid != sampleCID || path != "" {
			t.Fatalf("%s => %s %s %v", raw, cid, path, ok)
		}
	}
	cid, path, ok := Parse("ipfs://" + sampleCID + "/Folder/art%20work.png?filename=name.png")
	if !ok || cid != sampleCID || path != "/Folder/art%20work.png" {
		t.Fatal(cid, path, ok)
	}
	for _, tail := range []string{"/../x", "/%2e%2e/x", "/%252e%252e/x", "/a%2fb", "/a%255cb", "/a\\b", "/a%00b", "/a%2500b", "/a%zz", "/a//b", "/a/", "/a b", "/é", "?download=true", "?filename=a&download=b", "#fragment"} {
		if _, _, ok := Parse("ipfs://" + sampleCID + tail); ok {
			t.Fatalf("unsafe path accepted %s", tail)
		}
	}
	for _, raw := range []string{"https://cdn.example/art.png", "https://user:pass@gateway.example/ipfs/" + sampleCID, "https://gateway.example:8443/ipfs/" + sampleCID, "https://gateway.example/ipfs/" + sampleCID + "/../art", "data:image/png,hi", "/media/abc", "ar://abc", "ipns://example", "ipfs://QmFake"} {
		if _, _, ok := Parse(raw); ok {
			t.Fatal("non immutable reference accepted", raw)
		}
	}
}

func TestCIDValidation(t *testing.T) {
	if !ValidCID(sampleCID) {
		t.Fatal("CIDv0 rejected")
	}
	v1 := "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(append([]byte{1, 0x55, 0x12, 0x20}, make([]byte, 32)...)))
	if !ValidCID(v1) {
		t.Fatal("CIDv1 rejected", v1)
	}
	for _, cid := range []string{strings.ToUpper(v1), v1 + "a", "bafake", sampleCID + "1", strings.Replace(sampleCID, "R", "0", 1)} {
		if ValidCID(cid) {
			t.Fatal("malformed CID accepted", cid)
		}
	}
}

func TestSignedDescriptorProtocolAndStableDailyExpiry(t *testing.T) {
	s := Signer{Origin: "https://images.example", KeyID: "test-1", Key: []byte(strings.Repeat("k", 32))}
	now := time.Date(2026, 10, 16, 14, 5, 3, 0, time.UTC)
	d := s.Describe("ipfs://"+sampleCID+"/art.png?filename=download.png", now)
	if d == nil {
		t.Fatal("missing descriptor")
	}
	u, err := url.Parse(d.Small)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(u.Query().Get("token"), ".")
	if len(parts) != 2 || u.Path != "/v1/image" || u.Query().Get("preset") != "small" {
		t.Fatal(d)
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"v":1,"kid":"test-1","exp":1794700800,"cid":"` + sampleCID + `","path":"/art.png"}`
	if string(b) != want {
		t.Fatalf("wire payload mismatch\n%s\n%s", b, want)
	}
	mac := hmac.New(sha256.New, s.Key)
	mac.Write(b)
	if parts[1] != base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("signature mismatch")
	}
	if !strings.HasSuffix(d.Large, "preset=large") {
		t.Fatal("large preset missing")
	}
	if next := s.Describe("ipfs://"+sampleCID+"/art.png", now.Add(time.Hour)); *next != *d {
		t.Fatal("filename query or same-day request fragmented cache")
	}
	if s.Describe("https://cdn.example/art.png", now) != nil || (Signer{}).Describe("ipfs://"+sampleCID, now) != nil {
		t.Fatal("unsupported or disabled reference signed")
	}
	encoded, _ := json.Marshal(d)
	if strings.Contains(string(encoded), strings.Repeat("k", 32)) {
		t.Fatal("key leaked")
	}
}
