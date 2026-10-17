package indexer

import "testing"

func TestMediaURLGatewayNormalization(t *testing.T) {
	const content = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ/Folder/Art%20%23%3F.png?filename=Art+One%2B.png"
	const public = "https://gateway.pinata.cloud/ipfs/"
	for _, gateway := range []string{
		public,
		"https://ipfs.io/ipfs/",
		"https://moccasin-impressive-constrictor-229.mypinata.cloud/ipfs/",
	} {
		t.Run(gateway, func(t *testing.T) {
			if got := MediaURL(gateway + content); got != public+content {
				t.Fatalf("MediaURL() = %q, want %q", got, public+content)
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
	if got := MediaURL("ipfs://QmHash"); got != public+"QmHash" {
		t.Fatalf("legacy permissive normalization changed: %q", got)
	}
	// URL parsing must not turn filename bytes into delimiters or change the
	// original percent-encoding case when rewriting a recognized gateway.
	for _, path := range []string{"/a%2fb.png", "/a%2520b.png", "/a%3fb%23c.png"} {
		const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
		if got := MediaURL("https://ipfs.io/ipfs/" + cid + path); got != public+cid+path {
			t.Fatalf("encoded path changed: %q", got)
		}
	}
}

func TestMediaURLDedicatedRejectsUnsafeNormalization(t *testing.T) {
	const host = "https://moccasin-impressive-constrictor-229.mypinata.cloud"
	const content = "/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"
	for _, source := range []string{
		host + ":8443" + content, host + ":443" + content, host + ":" + content,
		host + content + "#fragment", host + content + "#", host + "/prefix" + content,
		host + content + "/a/../b.png", host + content + "/%2e%2e/b.png",
		host + content + "/%252e%252e/b.png", host + content + "/a%2fb.png",
		host + content + "/a%255cb.png", host + content + "/a%00b.png", host + content + "/a//b.png",
	} {
		if got := MediaURL(source); got != source {
			t.Errorf("unsafe dedicated URL canonicalized: %q -> %q", source, got)
		}
	}
}
