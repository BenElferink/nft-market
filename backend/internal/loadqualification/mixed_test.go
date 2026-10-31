package loadqualification

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/rehearsal"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func pureMixed(t *testing.T) *mixedFixture {
	t.Helper()
	spec, err := specification(MixedFixture)
	if err != nil {
		t.Fatal(err)
	}
	wallets, err := spec.walletsForFixture()
	if err != nil {
		t.Fatal(err)
	}
	return &mixedFixture{spec: spec, wallets: wallets, evidence: newMixedEvidence()}
}

func collectionTestWire(policy string) store.Document {
	return store.Document{"policyId": policy, "chain": "cardano", "title": "Policy 00000000", "description": "", "logo": "", "banner": "", "socials": store.Document{}, "ownerAddress": "", "nftCount": 64, "assetCount": 64, "floorLovelace": mixedPrice, "volumeLovelace": mixedVolume}
}

func publicEventFixture(m *mixedFixture, i int) store.Document {
	v := m.spec.identity(i, m.wallets)
	d := mixedEvent(m.spec, m.wallets, i)
	d["at"] = int64(7000 - i)
	d["title"] = v.Name
	d["label"] = "synthetic listed asset"
	d["ago"] = "local fixture"
	d["href"] = "/asset/cardano/" + v.Unit
	return d
}

func TestMixedPhaseArithmeticAndLimitsBind397Under512(t *testing.T) {
	m := pureMixed(t)
	base, err := fixturePhases(m.spec, m.wallets)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, p := range base {
		count += len(p.requests)
	}
	if count != 237 {
		t.Fatal("base load changed")
	}
	more := m.collectionPhases()
	if len(more) != 2 || more[0].name != "collections-catalog" || len(more[0].requests) != 24 || more[1].name != "assets-and-desks" || len(more[1].requests) != 32 {
		t.Fatal("mixed catalog mix differs")
	}
	for _, p := range more {
		count += len(p.requests)
	}
	count += 32 + 32 + 40
	limits, err := LimitsForFixture(MixedFixture)
	if err != nil || count != 397 || m.spec.plannedRequests != count || count > limits.Requests || limits.Requests != 512 || limits.TotalSeconds != 205 || limits.HTTPSeconds != 90 || limits.Concurrency != 2 || limits.QueueJobs != 8 || limits.ResponseBytes != 256*1024 || limits.PerRequestMS != 3000 {
		t.Fatal("NFT332 fixed phase arithmetic/bounds drifted", count)
	}
	profile, err := ProfileMapForFixture(nil, false, MixedFixture)
	if err != nil || profile.LocalFixtureName != MixedFixture || profile.Plan.Limits != limits {
		t.Fatal("mixed profile selection lost limits")
	}
	for _, p := range profile.Profiles {
		if p.Status != "unqualified" || p.AutomaticSelectionAllowed || p.QualifiedAt != nil {
			t.Fatal("mixed armed native profile")
		}
	}
}

func TestMixedCatalogValidatorsBindIdentityAmountsAndKnownArrays(t *testing.T) {
	m := pureMixed(t)
	req := mixedRequest{kind: "collection", spec: m.spec, wallets: m.wallets, policies: []string{mixedPolicy(0)}}
	valid := collectionTestWire(mixedPolicy(0))
	body, _ := json.Marshal(valid)
	if ok, _, _ := validateMixedResponse(body, req); !ok {
		t.Fatal("exact collection rejected")
	}
	for _, field := range []string{"policyId", "nftCount", "assetCount", "floorLovelace", "volumeLovelace"} {
		t.Run(field, func(t *testing.T) {
			d := collectionTestWire(mixedPolicy(0))
			delete(d, field)
			raw, _ := json.Marshal(d)
			if ok, _, _ := validateMixedResponse(raw, req); ok {
				t.Fatal("missing collection identity/economics accepted")
			}
		})
	}
	valid["volumeLovelace"] = json.Number(mixedVolume)
	body, _ = json.Marshal(valid)
	if ok, _, _ := validateMixedResponse(body, req); ok {
		t.Fatal("economic numeric value accepted")
	}
	for _, array := range []string{`null`, `{}`, `[]`} {
		req.kind = "collections"
		req.policies = []string{mixedPolicy(0), mixedPolicy(1), mixedPolicy(2), mixedPolicy(3)}
		if ok, _, _ := validateMixedResponse([]byte(array), req); ok {
			t.Fatal("absent/wrong catalog minted complete4rows")
		}
	}
	if len(mixedSaleIDs()) != 128 || len(mixedEventIDs()) != 256 || len(mixedEffectIDs()) != 8 {
		t.Fatal("exact owned ID allowlist changed")
	}
}

func TestMixedAssetKnownEmptyAndMissingAreDifferent(t *testing.T) {
	m := pureMixed(t)
	index := 2049
	v := m.spec.identity(index, m.wallets)
	listing := m.spec.listing(index, m.wallets)
	d := store.Document{"catalog": store.Document{"listings": []store.Document{listing}, "collections": []store.Document{collectionTestWire(v.Policy)}, "offers": []store.Document{}, "sales": []store.Document{}}, "resolved": store.Document{"listing": listing, "listed": true}, "story": store.Document{"events": []store.Document{}, "headline": "Synthetic known empty history"}}
	req := mixedRequest{kind: "asset", spec: m.spec, wallets: m.wallets, index: index}
	raw, _ := json.Marshal(d)
	if ok, _, _ := validateMixedResponse(raw, req); !ok {
		t.Fatal("known empty history rejected")
	}
	baseline := append([]byte(nil), raw...)
	for _, field := range []string{"offers", "sales", "listings", "collections"} {
		var mutated store.Document
		json.Unmarshal(baseline, &mutated)
		mutated["catalog"].(map[string]any)[field] = nil
		raw, _ = json.Marshal(mutated)
		if ok, _, _ := validateMixedResponse(raw, req); ok {
			t.Fatal("unknown catalog array became known empty")
		}
	}
}

func TestMixedHistoryFollowsCanonicalReturnedCursorWithoutRounding(t *testing.T) {
	m := pureMixed(t)
	for _, kind := range []string{"sales", "activity"} {
		limit, total := 4, 128
		if kind == "activity" {
			limit, total = 8, 256
		}
		for _, start := range []int{0, total - limit} {
			items := []store.Document{}
			for i := start; i < start+limit; i++ {
				if kind == "sales" {
					items = append(items, mixedSale(m.spec, m.wallets, i))
				} else {
					items = append(items, publicEventFixture(m, i))
				}
			}
			var next *string
			if start+limit < total {
				v, err := mixedHistoryCursor(kind, start+limit-1)
				if err != nil {
					t.Fatal(err)
				}
				next = &v
			}
			page := store.Document{"items": items, "nextCursor": next}
			if kind == "sales" {
				page["hasMore"] = next != nil
				page["asOf"] = int64(10000)
			}
			req := mixedRequest{kind: kind, spec: m.spec, wallets: m.wallets, start: start, count: limit}
			raw, _ := json.Marshal(page)
			if ok, cursor, _ := validateMixedResponse(raw, req); !ok || (next != nil && (cursor == nil || *cursor != *next)) {
				t.Fatal("exact canonical history rejected", kind, start)
			}
			if next != nil {
				wrong, _ := mixedHistoryCursor(kind, start+limit)
				page["nextCursor"] = wrong
			} else {
				page["nextCursor"] = "not-null"
			}
			raw, _ = json.Marshal(page)
			if ok, _, _ := validateMixedResponse(raw, req); ok {
				t.Fatal("cursor skipped/reused unknown position")
			}
			page["nextCursor"] = next
			delete(page, "items")
			raw, _ = json.Marshal(page)
			if ok, _, _ := validateMixedResponse(raw, req); ok {
				t.Fatal("missing history rows became empty")
			}
		}
	}
	for _, bad := range []struct {
		kind string
		last int
	}{{"unknown", 0}, {"sales", 128}, {"activity", 256}, {"sales", -1}} {
		if _, err := mixedHistoryCursor(bad.kind, bad.last); err == nil {
			t.Fatal("arbitrary history cursor accepted")
		}
	}
}

func TestMixedFreshnessRejectsUnknownPricesAndKeepsExactWalletIdentity(t *testing.T) {
	m := pureMixed(t)
	req := mixedRequest{kind: "freshness", spec: m.spec, wallets: m.wallets, index: 8}
	row := m.spec.listing(8, m.wallets)
	for _, price := range []string{mixedPrice, mixedUpdatedPrice, "9007199254740992"} {
		row["priceLovelace"] = price
		raw, _ := json.Marshal(store.Document{"items": []store.Document{row}})
		ok, _, updated := validateMixedResponse(raw, req)
		if ok != (price == mixedPrice) {
			t.Fatal("initial observation accepted changed or unknown amount")
		}
		req.allowUpdated = true
		ok, _, updated = validateMixedResponse(raw, req)
		if ok != (price == mixedPrice || price == mixedUpdatedPrice) || (ok && updated != (price == mixedUpdatedPrice)) {
			t.Fatal("freshness allowed imprecise/unexpected amount")
		}
		req.allowUpdated = false
	}
	row["priceLovelace"] = mixedUpdatedPrice
	row["seller"] = m.wallets[9]
	req.allowUpdated = true
	raw, _ := json.Marshal(store.Document{"items": []store.Document{row}})
	if ok, _, _ := validateMixedResponse(raw, req); ok {
		t.Fatal("wrong owner accepted as fresh")
	}
}

func TestMixedJobPayloadScopeAndFixedRetryTiming(t *testing.T) {
	for i := 0; i < 8; i++ {
		p, _ := json.Marshal(store.Document{"localFixture": true, "mixedIndex": i})
		got, ok := mixedJobIndex(&queue.Job{Queue: "local-load-qualification", Payload: p})
		if !ok || got != i {
			t.Fatal("fixed job identity rejected")
		}
	}
	for _, payload := range []string{`null`, `{}`, `{"localFixture":true}`, `{"localFixture":true,"mixedIndex":8}`, `{"localFixture":true,"mixedIndex":-1}`, `{"localFixture":false,"mixedIndex":0}`, `{"localFixture":true,"mixedIndex":0,"url":"secret"}`} {
		if _, ok := mixedJobIndex(&queue.Job{Queue: "local-load-qualification", Payload: []byte(payload)}); ok {
			t.Fatal("unbounded job payload accepted")
		}
	}
	if _, ok := mixedJobIndex(&queue.Job{Queue: "market-indexer-item", Payload: []byte(`{"localFixture":true,"mixedIndex":0}`)}); ok {
		t.Fatal("original queue job was adopted")
	}
	// First read starts the worker. Its final eight observations are at32..39s,
	// after Queue.Fail's real30s cooldown, with no run_at/lease backdating.
	for i := 32; i < 40; i++ {
		if time.Duration(i)*time.Second < 30*time.Second {
			t.Fatal("freshness ends before native cooldown")
		}
	}
	if queue.Visibility("local-load-qualification") != 90 {
		t.Fatal("native retry claim timestamp derivation must be reviewed")
	}
	m := pureMixed(t)
	for i, id := range m.ownedIDs() {
		if id != fmt.Sprintf("load-%04d", 8+i) || strings.HasPrefix(id, "local-") {
			t.Fatal("owned restore escaped exact allowlist")
		}
	}
}

func TestMixedWholeStateCannotExcludeOriginalOrOwnedRestorationFailures(t *testing.T) {
	makeSnapshot := func() rehearsal.Snapshot {
		return rehearsal.Snapshot{Tables: map[string]rehearsal.Digest{"operations.indexer_jobs": {Rows: 1, SHA256: "original-job"}, "application.listings": {Rows: 4097, SHA256: "books"}, "catalogue.assets": {Rows: 4096, SHA256: "assets"}, "catalogue.collections": {Rows: 64, SHA256: "collections"}, "operations.evidence_archive_records": {Rows: 8, SHA256: "cold-bytes"}, "catalogue.chain_history_transactions": {Rows: 2, SHA256: "original-null-and-empty"}}, Catalog: map[string]rehearsal.Digest{"grants": {Rows: 4, SHA256: "same"}}, Invariants: map[string]rehearsal.Digest{"claimsAndWindows": {Rows: 3, SHA256: "originals"}, "signedResyncAndCursors": {Rows: 2, SHA256: "signed"}}}
	}
	before, after := makeSnapshot(), makeSnapshot()
	after.Tables["operations.indexer_jobs"] = rehearsal.Digest{Rows: 9, SHA256: "own8completed"}
	if !mixedSnapshotEqual(before, after) {
		t.Fatal("exact state plus bounded owned queue rejected")
	}
	for _, table := range []string{"application.listings", "catalogue.assets", "catalogue.collections", "operations.evidence_archive_records", "catalogue.chain_history_transactions"} {
		after = makeSnapshot()
		after.Tables[table] = rehearsal.Digest{Rows: 0, SHA256: "changed"}
		if mixedSnapshotEqual(before, after) {
			t.Fatal("changed full table was excluded", table)
		}
	}
	after = makeSnapshot()
	after.Invariants["claimsAndWindows"] = rehearsal.Digest{Rows: 3, SHA256: "original-token-changed"}
	if mixedSnapshotEqual(before, after) {
		t.Fatal("original claim/window/completion mutation ignored")
	}
	after = makeSnapshot()
	after.Catalog["grants"] = rehearsal.Digest{Rows: 4, SHA256: "broadened"}
	if mixedSnapshotEqual(before, after) {
		t.Fatal("catalog permission mutation ignored")
	}
}

func TestMixedAtomicRequestCapDoesNotGrowWithDataset(t *testing.T) {
	target := &traffic{maximum: MixedRequests}
	var accepted atomic.Int32
	var group sync.WaitGroup
	for worker := 0; worker < 2; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for i := 0; i < 600; i++ {
				if target.take() {
					accepted.Add(1)
				}
			}
		}()
	}
	group.Wait()
	if accepted.Load() != 512 || target.used.Load() != 512 || target.take() {
		t.Fatal("fixed mixed request cap exceeded")
	}
}
