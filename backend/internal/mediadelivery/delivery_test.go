package mediadelivery

import (
	"encoding/base32"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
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

func TestProviderDescriptorsUseFixedSourceAndPresets(t *testing.T) {
	builder := Builder{Provider: "wsrv", Gateways: []string{"https://custom.example/ipfs/"}}
	original := "ipfs://" + sampleCID + "/Folder/art%20work%26name.png?filename=download.png"
	d := builder.Describe(original)
	if d == nil {
		t.Fatal("missing descriptor")
	}
	for _, test := range []struct{ raw, size string }{{d.Small, "384"}, {d.Large, "1024"}} {
		u, err := url.Parse(test.raw)
		if err != nil || u.Scheme != "https" || u.Host != "wsrv.nl" || u.Path != "/" {
			t.Fatal(test.raw, err)
		}
		q := u.Query()
		if q.Get("url") != "https://gateway.pinata.cloud/ipfs/"+sampleCID+"/Folder/art%20work%26name.png" {
			t.Fatal("source escaped incorrectly", q)
		}
		if len(q) != 8 || q.Get("w") != test.size || q.Get("h") != test.size || q.Get("fit") != "inside" || !q.Has("we") || q.Get("output") != "webp" || q.Get("q") != "75" || q.Get("n") != "-1" {
			t.Fatal("preset mismatch", q)
		}
		source, err := url.Parse(q.Get("url"))
		if err != nil || source.Path != "/ipfs/"+sampleCID+"/Folder/art work&name.png" || source.RawQuery != "" {
			t.Fatal("source URL mismatch", source, err)
		}
	}
	for _, raw := range []string{original, "https://custom.example/ipfs/" + sampleCID + "/Folder/art%20work%26name.png", "https://gateway.pinata.cloud/ipfs/" + sampleCID + "/Folder/art%20work%26name.png"} {
		if got := builder.Describe(raw); got == nil || *got != *d {
			t.Fatal("input gateway or filename fragmented descriptor", raw, got)
		}
	}
	for _, provider := range []string{"", "unknown", "https://evil.example"} {
		if got := (Builder{Provider: provider}).Describe(original); got != nil {
			t.Fatal("disabled or unsupported provider emitted descriptor", got)
		}
	}
	for _, raw := range []string{"https://cdn.example/art.png", "https://127.0.0.1/ipfs/" + sampleCID, "ipfs://" + sampleCID + "/%252e%252e/x"} {
		if got := builder.Describe(raw); got != nil {
			t.Fatal("unsafe identity described", raw, got)
		}
	}
}
