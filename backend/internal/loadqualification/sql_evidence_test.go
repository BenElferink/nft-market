package loadqualification

import (
	"encoding/json"
	"strings"
	"testing"
)

func observedDataset(spec fixtureSpec) DatasetEvidence {
	d := datasetPlan(spec)
	rows, policies, owners, maxOwned, dominant := int64(spec.rows), int64(spec.policies), int64(spec.wallets), int64(spec.rows/spec.wallets), int64(spec.dominantRows)
	d.ObservedSyntheticListings, d.ObservedPolicies, d.ObservedWallets, d.MaxWalletListings, d.DominantPolicyRows = &rows, &policies, &owners, &maxOwned, &dominant
	d.ObservedVenues = map[string]int64{}
	for i := 0; i < spec.rows; i++ {
		d.ObservedVenues[spec.venue(i)]++
	}
	return d
}

func TestDatasetUnknownAndContradictoryDimensionsCannotPass(t *testing.T) {
	for _, name := range []Fixture{SmokeFixture, VolumeFixture, SkewedFixture} {
		spec, _ := specification(name)
		if datasetMatches(spec, datasetPlan(spec)) {
			t.Fatal("planned dataset minted native observations")
		}
		if !datasetMatches(spec, observedDataset(spec)) {
			t.Fatal("exact observed dimensions rejected")
		}
		for label, mutate := range map[string]func(*DatasetEvidence){
			"rows absent":       func(d *DatasetEvidence) { d.ObservedSyntheticListings = nil },
			"policy wrong":      func(d *DatasetEvidence) { *d.ObservedPolicies-- },
			"owners wrong":      func(d *DatasetEvidence) { *d.ObservedWallets-- },
			"wallet truncated":  func(d *DatasetEvidence) { *d.MaxWalletListings++ },
			"skew wrong":        func(d *DatasetEvidence) { *d.DominantPolicyRows-- },
			"venue absent":      func(d *DatasetEvidence) { delete(d.ObservedVenues, "aggro") },
			"venue count wrong": func(d *DatasetEvidence) { d.ObservedVenues["aggro"]++ },
			"venue unknown":     func(d *DatasetEvidence) { d.ObservedVenues["secret"] = 1 },
		} {
			t.Run(string(name)+"/"+label, func(t *testing.T) {
				d := observedDataset(spec)
				mutate(&d)
				if datasetMatches(spec, d) {
					t.Fatal("contradictory observed dimensions accepted")
				}
			})
		}
	}
}

func TestRepresentativePlansKeepEstimatesAndNoIndexGuarantee(t *testing.T) {
	for _, raw := range []string{
		`[{"Plan":{"Node Type":"Seq Scan","Relation Name":"listings","Plan Rows":4096,"Total Cost":120.5,"Filter":"private-raw-plan-sentinel"}}]`,
		`[{"Plan":{"Node Type":"Limit","Plan Rows":5,"Total Cost":2.5,"Plans":[{"Node Type":"Index Scan","Relation Name":"listings","Index Name":"listings_page_order","Plan Rows":4096,"Total Cost":103}]}}]`,
		`[{"Plan":{"Node Type":"Result","Plan Rows":0,"Total Cost":0}}]`,
	} {
		nodes, err := summarizePlan([]byte(raw), map[string]bool{"listings_page_order": true})
		encoded, _ := json.Marshal(nodes)
		if err != nil || len(nodes) == 0 || strings.Contains(string(encoded), "private-raw-plan-sentinel") {
			t.Fatal("representative estimate projection differs")
		}
	}
	spec, _ := specification(VolumeFixture)
	wallets, _ := spec.walletsForFixture()
	queries := representativeQueries(spec, wallets)
	if len(queries) != 4 || queries[0].id != "ordered-head" || queries[1].id != "deep-keyset" || queries[2].id != "sparse-name" || queries[3].id != "wallet-owner" {
		t.Fatal("fixed representative query inventory differs")
	}
	for _, query := range queries {
		if !strings.HasPrefix(query.sql, "SELECT ") || strings.Contains(query.sql, ";") || strings.Contains(query.sql, "ANALYZE") {
			t.Fatal("representative SQL is not a fixed read")
		}
	}
	if !strings.Contains(sqlScope().Scope, "not traced handler SQL") || !strings.Contains(sqlScope().Scope, "no EXPLAIN ANALYZE") || sqlScope().Available {
		t.Fatal("representative plans claim actual handler tracing or measurements")
	}
}

func TestBitmapCombinationPlansKeepBoundedKnownProjection(t *testing.T) {
	for _, combination := range []string{"BitmapOr", "BitmapAnd"} {
		t.Run(combination, func(t *testing.T) {
			raw := `[{"Plan":{"Node Type":"Bitmap Heap Scan","Relation Name":"listings","Plan Rows":1024,"Total Cost":237.5,"Recheck Cond":"raw-plan-private-sentinel","Plans":[{"Node Type":"` + combination + `","Plan Rows":0,"Total Cost":12.5,"Plans":[{"Node Type":"Bitmap Index Scan","Index Name":"listings_pkey","Plan Rows":1024,"Total Cost":6},{"Node Type":"Bitmap Index Scan","Index Name":"listings_chain_listed","Plan Rows":1,"Total Cost":6.5}]}]}}]`
			nodes, err := summarizePlan([]byte(raw), map[string]bool{"listings_pkey": true, "listings_chain_listed": true})
			if err != nil || len(nodes) != 4 || nodes[1].NodeType != combination || nodes[1].EstimatedRows != 0 || nodes[1].TotalCost != 12.5 || nodes[2].Index != "listings_pkey" || nodes[3].Index != "listings_chain_listed" {
				t.Fatal("valid fixed bitmap combination projection rejected")
			}
			projected, _ := json.Marshal(nodes)
			if strings.Contains(string(projected), "raw-plan-private-sentinel") || strings.Contains(string(projected), "Recheck Cond") {
				t.Fatal("bitmap projection retained raw conditions")
			}
			if _, err := summarizePlan([]byte(raw), map[string]bool{"listings_pkey": true}); err == nil {
				t.Fatal("bitmap combination bypassed known-index guard")
			}
			if _, err := summarizePlan([]byte(strings.Replace(raw, `"Plan Rows":0,`, "", 1)), map[string]bool{"listings_pkey": true, "listings_chain_listed": true}); err == nil {
				t.Fatal("bitmap combination promoted missing estimate to zero")
			}
		})
	}
}

func TestPlanProjectionRejectsUnknownMissingAndUnboundedMetadata(t *testing.T) {
	for _, raw := range []string{
		`null`, `[]`, `{}`, `[{"Plan":null}]`, `[{"Plan":{"Node Type":"Seq Scan","Total Cost":1}}]`,
		`[{"Plan":{"Node Type":"Seq Scan","Plan Rows":0}}]`,
		`[{"Plan":{"Node Type":"Seq Scan","Plan Rows":null,"Total Cost":0}}]`,
		`[{"Plan":{"Node Type":"Seq Scan","Plan Rows":"4096","Total Cost":1}}]`,
		`[{"Plan":{"Node Type":"Seq Scan","Plan Rows":-1,"Total Cost":1}}]`,
		`[{"Plan":{"Node Type":"Seq Scan","Plan Rows":1,"Total Cost":-1}}]`,
		`[{"Plan":{"Node Type":"Secret-sentinel","Plan Rows":1,"Total Cost":1}}]`,
		`[{"Plan":{"Node Type":"Seq Scan","Relation Name":"unknown-secret-table","Plan Rows":1,"Total Cost":1}}]`,
		`[{"Plan":{"Node Type":"Index Scan","Index Name":"unknown-secret-index","Plan Rows":1,"Total Cost":1}}]`,
		strings.Repeat("x", 64*1024+1),
	} {
		_, err := summarizePlan([]byte(raw), nil)
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unknown/absent/unbounded metadata accepted or echoed")
		}
	}
	node := `{"Node Type":"Limit","Plan Rows":1,"Total Cost":1}`
	for i := 0; i < 14; i++ {
		node = `{"Node Type":"Limit","Plan Rows":1,"Total Cost":1,"Plans":[` + node + `]}`
	}
	if _, err := summarizePlan([]byte(`[{"Plan":`+node+`}]`), nil); err == nil {
		t.Fatal("unbounded plan depth accepted")
	}
	wide := `[{"Plan":{"Node Type":"Append","Plan Rows":1,"Total Cost":1,"Plans":[` + strings.TrimSuffix(strings.Repeat(`{"Node Type":"Result","Plan Rows":1,"Total Cost":1},`, 64), ",") + `]}}]`
	if _, err := summarizePlan([]byte(wide), nil); err == nil {
		t.Fatal("unbounded plan node count accepted")
	}
}
