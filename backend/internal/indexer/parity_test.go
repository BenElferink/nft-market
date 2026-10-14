package indexer

import (
	"bytes"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/store"
	"math/big"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"
)

func fixture(t *testing.T, name string, target any) {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/parity/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err = d.Decode(target); err != nil {
		t.Fatal(err)
	}
}

// Trait order is semantically unordered; file and event order remain significant.
func canonicalMetadata(d store.Document) any {
	raw, _ := json.Marshal(d)
	var v store.Document
	json.Unmarshal(raw, &v)
	if rows, ok := v["traits"].([]any); ok {
		sort.Slice(rows, func(i, j int) bool {
			a, _ := json.Marshal(rows[i])
			b, _ := json.Marshal(rows[j])
			return string(a) < string(b)
		})
	}
	return v
}
func TestCapturedMetadataParity(t *testing.T) {
	var data struct {
		Cases []struct {
			ID, Kind, Unit    string
			Input             any
			Current, Expected store.Document
		}
	}
	fixture(t, "metadata", &data)
	for _, c := range data.Cases {
		t.Run(c.ID, func(t *testing.T) {
			var got store.Document
			switch c.Kind {
			case "metadata":
				got = Metadata(c.Input)
			case "cip25":
				got = CIP25(c.Input, c.Unit)
			case "cip68":
				got = CIP68(c.Input)
			case "merge":
				got = MergeMetadata(c.Current, Metadata(c.Input))
			default:
				t.Fatalf("unknown kind %s", c.Kind)
			}
			// The old implementation dropped the first file's MIME/name when
			// using that file as the hero. Retaining those hints is compatible.
			if c.ID == "file-only" {
				rows, _ := got["files"].([]store.Document)
				if len(rows) == 1 {
					if store.String(rows[0], "mime") != "video/mp4" || store.String(rows[0], "name") != "film" {
						t.Error("file hints lost")
					}
					trimmed := store.Document{"src": rows[0]["src"]}
					got["files"] = []store.Document{trimmed}
				}
			}
			if !reflect.DeepEqual(canonicalMetadata(got), canonicalMetadata(c.Expected)) {
				t.Errorf("TypeScript parity mismatch\ngot  %s\nwant %s", store.JSON(got), store.JSON(c.Expected))
			}
		})
	}
}
func canonicalEvent(d store.Document) store.Document {
	out := store.Document{}
	for k, v := range d {
		if v == nil || k == "atMs" {
			continue
		}
		if k == "at" {
			if at, err := time.Parse(time.RFC3339Nano, v.(string)); err == nil {
				v = at.UTC().Format(time.RFC3339)
			}
		}
		out[k] = v
	}
	raw, _ := json.Marshal(out)
	json.Unmarshal(raw, &out)
	return out
}
func TestCapturedSpendActivityParity(t *testing.T) {
	var data struct {
		Cases []struct {
			ID    string
			Input struct {
				TxHash, SpentAt                                            string
				Watch                                                      []string
				SpentListings, SpentOffers, CreatedListings, CreatedOffers []store.Document
				Outputs                                                    []struct {
					Address, Lovelace string
					Units             []string
				}
			}
			Expected []store.Document
		}
	}
	fixture(t, "activity", &data)
	for _, c := range data.Cases {
		t.Run(c.ID, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339Nano, c.Input.SpentAt)
			if err != nil {
				t.Fatal(err)
			}
			watch := []Venue{}
			for _, a := range c.Input.Watch {
				watch = append(watch, Venue{Address: a})
			}
			outputs := []TxOutput{}
			for _, o := range c.Input.Outputs {
				n, ok := new(big.Int).SetString(o.Lovelace, 10)
				if !ok {
					t.Fatal("bad fixture quantity")
				}
				outputs = append(outputs, TxOutput{o.Address, n, o.Units})
			}
			got := EventsFromSpend(c.Input.TxHash, at, c.Input.SpentListings, c.Input.SpentOffers, c.Input.CreatedListings, c.Input.CreatedOffers, outputs, watch)
			actual, expected := []store.Document{}, []store.Document{}
			for _, e := range got {
				actual = append(actual, canonicalEvent(e))
			}
			for _, e := range c.Expected {
				expected = append(expected, canonicalEvent(e))
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Errorf("TypeScript spend parity mismatch\ngot  %s\nwant %s", store.JSON(actual), store.JSON(expected))
			}
		})
	}
}
func TestCapturedBlockAndNarrowParity(t *testing.T) {
	var data struct {
		Cases struct {
			Blocks []struct {
				ID       string
				Input    store.Document
				Expected struct {
					OK    bool
					Block struct {
						Height, Slot int64
						Hash         string
						Transactions []struct {
							Mints []struct{ PolicyID, AssetName, Quantity string }
						}
					}
				}
			}
			Narrow []struct {
				Start, End int64
				Expected   []int64
			}
		}
	}
	fixture(t, "blocks", &data)
	for _, c := range data.Cases.Blocks {
		t.Run(c.ID, func(t *testing.T) {
			b, err := ParseBlock(c.Input)
			var units map[string]*big.Int
			if err == nil {
				units, err = MintUnits(b)
			}
			if (err == nil) != c.Expected.OK {
				t.Fatalf("validity got=%v want=%v error=%v", err == nil, c.Expected.OK, err)
			}
			if err != nil {
				return
			}
			if b.Height != c.Expected.Block.Height || b.Slot != c.Expected.Block.Slot || b.Hash != c.Expected.Block.Hash {
				t.Errorf("identity got=%+v want=%+v", b, c.Expected.Block)
			}
			expected := map[string]*big.Int{}
			for _, tx := range c.Expected.Block.Transactions {
				for _, m := range tx.Mints {
					unit := m.PolicyID + m.AssetName
					if expected[unit] == nil {
						expected[unit] = new(big.Int)
					}
					n, _ := new(big.Int).SetString(m.Quantity, 10)
					expected[unit].Add(expected[unit], n)
				}
			}
			if !reflect.DeepEqual(units, expected) {
				t.Errorf("mint/burn got=%v want=%v", units, expected)
			}
		})
	}
	for _, c := range data.Cases.Narrow {
		t.Run("narrow-"+big.NewInt(c.End-c.Start).String(), func(t *testing.T) {
			end, ok := Narrow(c.Start, c.End)
			if ok != (c.Expected != nil) || (ok && end != c.Expected[1]) {
				t.Errorf("narrow %d..%d got=%d,%v want=%v", c.Start, c.End, end, ok, c.Expected)
			}
		})
	}
}
func TestMetadataRejectsUnsafeURLsAndMalformedDatum(t *testing.T) {
	for _, raw := range []string{"javascript:alert(1)", "https://user:password@example.com/art", "file:///etc/passwd", "http://"} {
		if got := MediaURL(raw); got != "" {
			t.Errorf("unsafe media accepted %q", raw)
		}
	}
	for _, raw := range []string{"not hex", "d8799f", ""} {
		if got := CIP68(raw); len(got) != 0 {
			t.Errorf("invalid datum emitted metadata %q: %v", raw, got)
		}
	}
}
