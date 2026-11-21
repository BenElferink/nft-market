package indexer

import "testing"

func TestMediaURLGatewayNormalization(t *testing.T) {
	const content = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ/Folder/Art%20%23%3F.png?filename=Art+One%2B.png"
	const public = "https://gateway.pinata.cloud/ipfs/"
	const ref = "ipfs://"
	for _, gateway := range []string{
		public,
		"https://ipfs.io/ipfs/",
		"https://moccasin-impressive-constrictor-229.mypinata.cloud/ipfs/",
	} {
		t.Run(gateway, func(t *testing.T) {
			if got := MediaURL(gateway + content); got != ref+content {
				t.Fatalf("MediaURL() = %q, want %q", got, ref+content)
			}
		})
	}
	for _, gateway := range []string{
		"https://unrelated.mypinata.cloud/ipfs/",
		"https://moccasin-impressive-constrictor-229.mypinata.cloud.evil.example/ipfs/",
	} {
		if got := MediaURL(gateway + content); got != gateway+content {
			t.Fatalf("unrecognized gateway changed: %q", got)
		}
	}
	const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	for in, want := range map[string]string{
		"ipfs://QmHash":                   ref + "QmHash",
		"ipfs://ipfs/QmHash/a.png":        ref + "QmHash/a.png",
		"IPFS://" + cid + "/a.png":        ref + cid + "/a.png",
		"ipfs/QmHash":                     ref + "QmHash",
		cid:                               ref + cid,
		cid + "/x.png?filename=x.png":     ref + cid + "/x.png?filename=x.png",
		ref + cid + "/x.png?filename=a+b": ref + cid + "/x.png?filename=a+b",
		"ar://abc":                        "https://arweave.net/abc",
		"https://cdn.example/a.png":       "https://cdn.example/a.png",
		"https://api.example/media/" + "0123456789abcdef0123456789abcdef": "https://api.example/media/0123456789abcdef0123456789abcdef",
	} {
		if got := MediaURL(in); got != want {
			t.Errorf("MediaURL(%q) = %q, want %q", in, got, want)
		}
		if got := MediaURL(MediaURL(in)); got != want {
			t.Errorf("MediaURL is not idempotent for %q: %q", in, got)
		}
	}
	// URL parsing must not turn filename bytes into delimiters or change the
	// original percent-encoding case when rewriting a recognized gateway.
	for _, path := range []string{"/a%2fb.png", "/a%2520b.png", "/a%3fb%23c.png"} {
		if got := MediaURL("https://ipfs.io/ipfs/" + cid + path); got != ref+cid+path {
			t.Fatalf("encoded path changed: %q", got)
		}
	}
}

func TestMediaURLRetiredGatewayRejectsUnsafeReferences(t *testing.T) {
	const host = "https://moccasin-impressive-constrictor-229.mypinata.cloud"
	const content = "/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	for _, source := range []string{
		host + ":8443" + content, host + ":443" + content, host + ":" + content,
		host + content + "#fragment", host + content + "#", host + "/prefix" + content,
		host + content + "/a/../b.png", host + content + "/%2e%2e/b.png",
		host + content + "/%252e%252e/b.png", host + content + "/a%2fb.png",
		host + content + "/a%255cb.png", host + content + "/a%00b.png", host + content + "/a//b.png",
	} {
		if got := MediaURL(source); got != "" {
			t.Errorf("unsafe retired gateway URL retained: %q -> %q", source, got)
		}
	}
}

func TestSameMediaIsFormInsensitive(t *testing.T) {
	const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	old := "https://gateway.pinata.cloud/ipfs/" + cid + "/a%20b.png?filename=a.png"
	ref := "ipfs://" + cid + "/a%20b.png?filename=a.png"
	if !SameMedia(old, ref) || !SameMedia(ref, old) || !SameMedia(old, old) || !SameMedia(ref, ref) {
		t.Fatal("old and new stored forms must compare equal")
	}
	if SameMedia(old, "ipfs://"+cid+"/other.png") || SameMedia(ref, "") || SameMedia("", old) {
		t.Fatal("different media compared equal")
	}
	if !SameMedia("https://api.example/media/x", "https://api.example/media/x") || SameMedia("https://api.example/media/x", "https://api.example/media/y") {
		t.Fatal("non-IPFS values compare by exact value")
	}
	// A rejected retired-host URL is returned unchanged, never collapsed to "".
	bad := "https://moccasin-impressive-constrictor-229.mypinata.cloud/ipfs/" + cid + "#x"
	if CanonicalMediaRef(bad) != bad || SameMedia(bad, "") {
		t.Fatal("rejected value must stay distinct")
	}
}

// Legacy rows are the gateway prefix plus the raw content verbatim; the
// canonical form is the byte-identical prefix swap, and keys compare decoded paths.
func TestLegacyRowsConvertByPrefixSwapAndCompareByDecodedKey(t *testing.T) {
	const legacy = "https://gateway.pinata.cloud/ipfs/"
	const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	for _, tail := range []string{"/a b.mp3", "/ártwork.mp3", "/a (1).mp3", "/a#b.mp3", "/a%zz.mp3", "/a%20b.mp3", "/a%C3%A1.mp3?filename=a b.mp3", ""} {
		if got := CanonicalMediaRef(legacy + cid + tail); got != "ipfs://"+cid+tail {
			t.Errorf("CanonicalMediaRef(%q) = %q", legacy+cid+tail, got)
		}
		if !SameMedia(legacy+cid+tail, "ipfs://"+cid+tail) {
			t.Errorf("legacy and ref differ for %q", tail)
		}
	}
	for _, pair := range [][2]string{
		{"ipfs://" + cid + "/a b.mp3", "ipfs://" + cid + "/a%20b.mp3"},
		{legacy + cid + "/a (1).mp3", "ipfs://" + cid + "/a%20(1).mp3"},
		{legacy + cid + "/a (1).mp3", "ipfs://" + cid + "/a%20%281%29.mp3"},
		{"ipfs://" + cid + "/ártwork.mp3", "ipfs://" + cid + "/%C3%A1rtwork.mp3"},
		{"ipfs://" + cid + "/a%2fb", "ipfs://" + cid + "/a%2Fb"},
	} {
		if !SameMedia(pair[0], pair[1]) || !SameMedia(pair[1], pair[0]) {
			t.Errorf("expected same media: %q %q", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{
		{"ipfs://" + cid + "/a#b.mp3", "ipfs://" + cid + "/a.mp3"},
		{"ipfs://" + cid + "/a%zz.mp3", "ipfs://" + cid + "/a.mp3"},
		{"ipfs://" + cid + "/a.mp3?filename=x", "ipfs://" + cid + "/a.mp3"},
		{"ipfs://" + cid + "/a%25zz", "ipfs://" + cid + "/a%zz2"},
	} {
		if SameMedia(pair[0], pair[1]) {
			t.Errorf("expected different media: %q %q", pair[0], pair[1])
		}
	}
}
