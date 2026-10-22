package cardano

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestJPGV2PairProceedsTagBindsBothExactReferences(t *testing.T) {
	ask, offer := Ref{TxHash: strings.Repeat("ab", 32), Index: 7}, Ref{TxHash: strings.Repeat("cd", 32), Index: 65535}
	tag, err := JPGV2PairProceedsTag(ask, offer)
	if err != nil || hex.EncodeToString(tag) != "d6479bf43e30d9d7acedc162149bfa37e1a929097f5f55fb0d5e3b98fe6008d2" {
		t.Fatal("cross-language marker changed", hex.EncodeToString(tag), err)
	}
	for _, pair := range [][2]Ref{{offer, ask}, {Ref{TxHash: ask.TxHash, Index: 8}, offer}, {ask, Ref{TxHash: offer.TxHash, Index: 1}}} {
		changed, e := JPGV2PairProceedsTag(pair[0], pair[1])
		if e != nil || bytes.Equal(changed, tag) {
			t.Fatal("marker lost source identity", e)
		}
	}
	for _, pair := range [][2]Ref{{ask, ask}, {Ref{TxHash: strings.ToUpper(ask.TxHash), Index: 7}, offer}, {ask, Ref{TxHash: offer.TxHash, Index: 65536}}, {Ref{TxHash: "bad"}, offer}} {
		if _, e := JPGV2PairProceedsTag(pair[0], pair[1]); e == nil {
			t.Fatal("invalid pair reference accepted", pair)
		}
	}
}
