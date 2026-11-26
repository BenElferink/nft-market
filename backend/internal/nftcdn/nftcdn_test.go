package nftcdn

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const (
	policy1 = "7eae28af2208be856f7a119668ae52a49b73725e326dc16579dcc373"
	policy2 = "1e349c9bdea19fd6c147626a5260bc44b71635f398b67c59881df209"
	handle  = "f0ff48bbb7bbe9d59a40f1ce90e9e9d0ff5002ec48f232b49ca0fb9a"
	sample  = "asset1cpfcfxay6s73xez8srvhf0pydtd9yqs8hyfawv"
)

func TestFingerprintKnownAnswers(t *testing.T) {
	for _, v := range [][2]string{
		{policy1, "asset1rjklcrnsdzqp65wjgrg55sy9723kw09mlgvlc3"},
		{"7eae28af2208be856f7a119668ae52a49b73725e326dc16579dcc37e", "asset1nl0puwxmhas8fawxp8nx4e2q3wekg969n2auw3"},
		{policy2, "asset1uyuxku60yqe57nusqzjx38aan3f2wq6s93f6ea"},
		{policy1 + "504154415445", "asset13n25uv0yaf5kus35fm2k86cqy60z58d9xmde92"},
		{policy2 + "504154415445", "asset1hv4p5tv2a837mzqrst04d0dcptdjmluqvdx9k3"},
		{policy2 + policy1, "asset1aqrdypg669jgazruv5ah07nuyqe0wxjhe2el6f"},
		{policy1 + policy2, "asset17jd78wukhtrnmjh3fngzasxm8rck0l2r4hhyyt"},
		{policy1 + strings.Repeat("0", 64), "asset1pkpwyknlvul7az0xx8czhl60pyel45rpje4z8w"},
		{handle + "000de14068616e7376616e6465727363686f74", "asset16zg5d0etf9lfpud6purv0r2mjqpyqn04a88vkt"},
		{handle + "000de140636e66742e32303231", "asset1fmerqmwzg4see3drh95jkh24rly2u209rmtclk"},
		{handle + "000de1406b6e65657061696e", "asset1xt0qpwn4zkexdas9kylx39sywgc0vln3yvspg7"},
	} {
		if got, ok := Fingerprint(v[0]); !ok || got != v[1] {
			t.Errorf("%s: got %q ok=%v want %q", v[0], got, ok, v[1])
		}
	}
}

func TestFingerprintRejectsInvalidUnitsAndReferenceTokens(t *testing.T) {
	for _, unit := range []string{"", policy1[:54], policy1 + "0", policy1 + "zz", strings.ToUpper(policy1) + "zz", policy1 + strings.Repeat("00", 33), handle + "000643b068616e64", handle + "000643B068616E64"} {
		if fp, ok := Fingerprint(unit); ok {
			t.Errorf("accepted %q as %q", unit, fp)
		}
	}
	if _, ok := Fingerprint(strings.ToUpper(policy1)); !ok {
		t.Error("uppercase hex is the same bytes")
	}
}

// The three tk vectors come from nftcdn's unmodified reference signer with its
// public preprod sample key. The sample URLs are public documentation.
func TestSignedURLsMatchOfficialPreprodSample(t *testing.T) {
	s := ForNetwork("preprod", nil)
	for _, v := range []struct{ path, query, want string }{
		{"/image", "", "OfpHQCOgPhDzWcp0G23pYJYaCWpPIIiHCpSfWFWeAY4"},
		{"/image", "size=256&", "4xd-EThHgOQemNPHmWI6L9Yj5T1Ssb2Jn-Uox3ucwM8"},
		{"/metadata", "", "roirWEeSFpwJ7ZXnJZgy8asU_e0e12t1qKmLGd_LfUk"},
	} {
		got := s.sign(sample, v.path, v.query)
		want := "https://" + sample + ".preprod.nftcdn.io" + v.path + "?" + v.query + "tk=" + v.want
		if got != want {
			t.Errorf("%s?%s: got %s want %s", v.path, v.query, got, want)
		}
	}
}

func TestAssetURLVariants(t *testing.T) {
	unit := policy1 + "504154415445"
	fp, _ := Fingerprint(unit)
	s := ForNetwork("preview", nil)
	for _, v := range []struct {
		variant string
		gif     bool
		want    string
	}{
		{"thumb256", false, "https://" + fp + ".preview.nftcdn.io/image?size=256"},
		{"thumb512", false, "https://" + fp + ".preview.nftcdn.io/image?size=512"},
		{"large", false, "https://" + fp + ".preview.nftcdn.io/image?size=1024"},
		{"original", false, "https://" + fp + ".preview.nftcdn.io/image"},
		{"still", false, "https://" + fp + ".preview.nftcdn.io/image?size=1024"},
		{"thumb256", true, "https://" + fp + ".preview.nftcdn.io/image?size=256"},
		{"thumb512", true, "https://" + fp + ".preview.nftcdn.io/image?size=512"},
		{"still", true, "https://" + fp + ".preview.nftcdn.io/image?size=1024"},
		{"large", true, "https://" + fp + ".preview.nftcdn.io/preview?size=1024"},
		{"original", true, "https://" + fp + ".preview.nftcdn.io/image"},
	} {
		got, ok := s.AssetURL(unit, v.variant, v.gif)
		if !ok || got != v.want {
			t.Errorf("%s gif=%v: %q ok=%v want %q", v.variant, v.gif, got, ok, v.want)
		}
	}
	if _, ok := s.AssetURL(unit, "huge", false); ok {
		t.Error("unknown variant accepted")
	}
	mainnet := ForNetwork("mainnet", bytes.Repeat([]byte{7}, KeyLength))
	got, _ := mainnet.AssetURL(unit, "thumb256", false)
	if !strings.HasPrefix(got, "https://"+fp+".aggro.nftcdn.io/image?size=256&tk=") || strings.Contains(got, "=") && strings.Count(got, "=") != 2 {
		t.Errorf("mainnet URL shape %q", got)
	}
	if ForNetwork("mainnet", nil) != nil || ForNetwork("devnet", nil) != nil {
		t.Error("mainnet without a key, or an unknown network, must have no signer")
	}
}

func TestDecodeKeyIsStrictAndConstant(t *testing.T) {
	good := "7FoxfBgV2k+RSz6UUts3/fG1edG7oIGXxdtIVCdalaI="
	if _, err := DecodeKey(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "short", good[:42] + "==", good + "=", strings.Replace(good, "+", "-", 1), "7FoxfBgV2k+RSz6UUts3/fG1edG7oIGXxdtIVCdalaJ="} {
		_, err := DecodeKey(bad)
		if err == nil || strings.Contains(err.Error(), bad) && bad != "" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestKeyNeverPrints(t *testing.T) {
	key, _ := DecodeKey("7FoxfBgV2k+RSz6UUts3/fG1edG7oIGXxdtIVCdalaI=")
	signer := ForNetwork("mainnet", key)
	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("x", "key", key, "signer", signer)
	j, _ := json.Marshal(map[string]any{"key": key, "signer": signer})
	out := fmt.Sprintf("%v|%+v|%#v|%s|%x|%d|%v|%+v|%s|%s", key, key, key, key, key, key, signer, signer, logs.String(), j)
	for _, leak := range []string{"7Fox", "FoxfB", "ec5a", "EC5A", "[236"} {
		if strings.Contains(out, leak) {
			t.Fatalf("key material leaked (%s): %s", leak, out)
		}
	}
	// Value printing, pointer printing and embedding must not expose the key.
	type embedder struct {
		Signer
		n int
	}
	type holder struct{ s Signer }
	more := fmt.Sprintf("%+v|%#v|%v|%s|%+v|%#v|%+v|%v|%+v", *signer, *signer, *signer, *signer, signer, signer, embedder{Signer: *signer}, holder{*signer}, &holder{*signer})
	raw := fmt.Sprintf("%x|%v", []byte(key), []byte(key))
	if strings.Contains(more, "ec5a") || strings.Contains(more, "[236") || strings.Contains(more, raw[:8]) {
		t.Fatalf("signer value leaked key: %s", more)
	}
	if !strings.Contains(out, "[redacted]") {
		t.Fatal("redaction marker missing")
	}
}
