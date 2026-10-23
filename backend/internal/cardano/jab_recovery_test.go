package cardano

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
)

func TestJabRecoveryExactDeployedV2ProgramProof(t *testing.T) {
	var deployments struct {
		Profiles []struct {
			Profile, PaymentHash, Language, CBOR, BytecodeSha256 string
			SerializedBytes                                      int
		}
	}
	legacyFixture(t, "jab-recovery-deployments.json", &deployments)
	if len(deployments.Profiles) != 2 {
		t.Fatal("missing exact V2 deployments")
	}
	programs := map[string]common.PlutusV2Script{}
	for _, d := range deployments.Profiles {
		raw, err := hex.DecodeString(d.CBOR)
		if err != nil {
			t.Fatal(err)
		}
		program := common.PlutusV2Script(raw)
		sum := sha256.Sum256(raw)
		want := JabInstantBuyHash
		if d.Profile == "jab-offer" {
			want = JabOfferHash
		}
		if d.Language != "PlutusV2" || d.PaymentHash != want || program.Hash().String() != want || len(raw) != d.SerializedBytes || hex.EncodeToString(sum[:]) != d.BytecodeSha256 {
			t.Fatal("deployed JOB V2 identity differs", d.Profile)
		}
		programs[d.Profile] = program
	}
	var fixture struct {
		ProtocolMajor uint
		Vectors       []struct {
			Profile, Name, DatumCBOR, RedeemerCBOR, ContextCBOR string
			Expected                                            bool
		}
	}
	legacyFixture(t, "jab-recovery-program-vectors.json", &fixture)
	if fixture.ProtocolMajor != 11 || len(fixture.Vectors) != 63 {
		t.Fatal("missing qualified JOB V2 controls")
	}
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV2"]
	params := make([]int64, len(model))
	for i := range params {
		value, ok := model[strconv.Itoa(i)]
		if !ok {
			t.Fatal("missing V2 cost parameter")
		}
		params[i] = value
	}
	evaluator, err := common.PooledEvalContext(lang.LanguageVersionV2, fixture.ProtocolMajor, params)
	if err != nil {
		t.Fatal(err)
	}
	accepted := 0
	seen := map[string]bool{}
	for _, v := range fixture.Vectors {
		name := v.Profile + ":" + v.Name
		if seen[name] {
			t.Fatal("duplicate proof", name)
		}
		seen[name] = true
		t.Run(name, func(t *testing.T) {
			decode := func(raw string) data.PlutusData {
				bytes, err := hex.DecodeString(raw)
				if err != nil {
					t.Fatal(err)
				}
				value, err := data.Decode(bytes)
				if err != nil {
					t.Fatal(err)
				}
				return value
			}
			units, err := programs[v.Profile].Evaluate(decode(v.DatumCBOR), decode(v.RedeemerCBOR), decode(v.ContextCBOR), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, evaluator)
			if (err == nil) != v.Expected || units.Memory <= 0 || units.Steps <= 0 {
				t.Fatal("exact V2 cancellation outcome differs", err)
			}
			decoded, err := ParseJabRecoveryDatum(v.DatumCBOR, v.Profile, "mainnet")
			rejected := strings.HasPrefix(v.Name, "cancel-malformed-") || v.Name == "cancel-script-owner"
			if (err != nil) != rejected || !rejected && (decoded == nil || decoded.Owner == "") {
				t.Fatal("typed qualifier differs from program-proven datum bound", err)
			}
			if v.Name == "cancel-owner-pointer-stake" {
				raw, _ := Datum(v.DatumCBOR)
				f, _ := jabFields(raw, 0, map[string]int{"jab-instant-buy": 5, "jab-offer": 6}[v.Profile])
				want, _ := DecodePlutusMarketAddress(f[0], "mainnet")
				if decoded.Address != want || decoded.Owner != strings.Repeat("11", 28) {
					t.Fatal("pointer stake changed cancellation payment authority")
				}
			}
		})
		if v.Expected {
			accepted++
		}
	}
	if accepted != 32 {
		t.Fatal("success/control coverage differs")
	}
	for _, profile := range []string{"jab-instant-buy", "jab-offer"} {
		for _, name := range []string{"cancel-native-bundle", "cancel-fungible-token-source", "cancel-underfunded-ada-escrow", "cancel-typed-nonstandard-fees-royalty", "cancel-malformed-unused-fields", "cancel-missing-owner-signature", "cancel-no-owner-refund"} {
			if !seen[profile+":"+name] {
				t.Fatal("decisive recovery vector missing", profile, name)
			}
		}
	}
}

func TestJabRecoveryRejectsMalformedTypedEnvelopeWithoutSaleRestrictions(t *testing.T) {
	owner, _ := JabAddressData(jabTestKey("11"))
	token := jabConstr(1, jabConstr(0, []byte{1}, int64(-1)))
	for _, offer := range []bool{false, true} {
		profile, last := "jab-instant-buy", 4
		if offer {
			profile, last = "jab-offer", 5
		}
		fields := []any{owner, token, jabConstr(1), int64(-1)}
		if offer {
			fields = append(fields, jabConstr(1, decodeTestHex(t, strings.Repeat("44", 28))))
		}
		fields = append(fields, jabConstr(0, jabConstr(0, int64(-100), token)))
		parsed, err := ParseJabRecoveryDatum(jabConstr(0, fields...), profile, "mainnet")
		if err != nil || parsed.Owner != strings.Repeat("11", 28) || offer && (parsed.TargetKind != "collection" || parsed.Policy != strings.Repeat("44", 28)) {
			t.Fatal("typed economic nonstandard form was rejected", err)
		}
		for _, index := range []int{1, 2, 3, last} {
			f := append([]any{}, fields...)
			if index == 3 {
				f[index] = []byte{}
			} else {
				f[index] = int64(0)
			}
			if _, err := ParseJabRecoveryDatum(jabConstr(0, f...), profile, "mainnet"); err == nil {
				t.Fatal("malformed generated decoder field accepted", index)
			}
		}
		if _, err := ParseJabRecoveryDatum(jabConstr(0, fields...), profile, "preview"); err == nil {
			t.Fatal("non-mainnet recovery accepted")
		}
	}
}
func decodeTestHex(t *testing.T, raw string) []byte {
	t.Helper()
	b, err := hex.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestJabRecoveryPointerLedgerBoundsMatchBrowser(t *testing.T) {
	key := strings.Repeat("11", 28)
	enterprise, _ := FromKeys(key, "", "mainnet")
	for _, profile := range []string{"jab-instant-buy", "jab-offer"} {
		for _, point := range [][3]int64{{1, 2, 3}, {0xffffffff, 0xffff, 0xffff}, {0x100000000, 0, 0}, {0, 0x10000, 0}, {0, 0, 0x10000}, {-1, 0, 0}} {
			owner := jabConstr(0, jabConstr(0, decodeTestHex(t, key)), jabConstr(0, jabConstr(1, point[0], point[1], point[2])))
			fields := []any{owner, jabConstr(1, jabConstr(0, []byte{1}, int64(-1))), jabConstr(1), int64(-1)}
			if profile == "jab-offer" {
				fields = append(fields, jabConstr(1, decodeTestHex(t, strings.Repeat("44", 28))))
			}
			fields = append(fields, jabConstr(1))
			parsed, err := ParseJabRecoveryDatum(jabConstr(0, fields...), profile, "mainnet")
			if err != nil || parsed.Owner != key {
				t.Fatalf("%s pointer %v: %v", profile, point, err)
			}
			want := enterprise
			if point[0] >= 0 && point[0] <= 0xffffffff && point[1] <= 0xffff && point[2] <= 0xffff {
				want, err = DecodePlutusMarketAddress(owner, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
			}
			if parsed.Address != want {
				t.Fatalf("%s pointer %v refund mismatch: %s", profile, point, parsed.Address)
			}
		}
	}
}
