package loadqualification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type DatasetEvidence struct {
	Scope                     string           `json:"scope"`
	PlannedSyntheticListings  int              `json:"plannedSyntheticListings"`
	PlannedPolicies           int              `json:"plannedPolicies"`
	PlannedWallets            int              `json:"plannedWallets"`
	ObservedSyntheticListings *int64           `json:"observedSyntheticListings"`
	ObservedPolicies          *int64           `json:"observedPolicies"`
	ObservedWallets           *int64           `json:"observedWallets"`
	MaxWalletListings         *int64           `json:"maxWalletListings"`
	DominantPolicyRows        *int64           `json:"dominantPolicyRows"`
	ObservedVenues            map[string]int64 `json:"observedVenues"`
}

func datasetPlan(spec fixtureSpec) DatasetEvidence {
	return DatasetEvidence{Scope: "only rows tagged local-load-fixture; excludes preserved original economic/signed/NULL/claim cohort", PlannedSyntheticListings: spec.rows, PlannedPolicies: spec.policies, PlannedWallets: spec.wallets}
}

type RelationEvidence struct {
	Name          string  `json:"name"`
	RelationBytes int64   `json:"relationBytes"`
	IndexBytes    int64   `json:"indexBytes"`
	TotalBytes    int64   `json:"totalBytes"`
	EstimatedRows float64 `json:"estimatedRows"`
}

type IndexEvidence struct {
	Name     string `json:"name"`
	Relation string `json:"relation"`
	Bytes    int64  `json:"bytes"`
	Ready    bool   `json:"ready"`
	Valid    bool   `json:"valid"`
}

type PlanNode struct {
	NodeType      string  `json:"nodeType"`
	Relation      string  `json:"relation,omitempty"`
	Index         string  `json:"index,omitempty"`
	EstimatedRows float64 `json:"estimatedRows"`
	TotalCost     float64 `json:"totalCost"`
}

type QueryPlan struct {
	ID      string     `json:"id"`
	Analyze bool       `json:"analyze"`
	Nodes   []PlanNode `json:"nodes"`
}

type LocalSQLEvidence struct {
	Scope             string             `json:"scope"`
	Available         bool               `json:"available"`
	AnalyzedRelations []string           `json:"analyzedRelations"`
	Relations         []RelationEvidence `json:"relations"`
	Indexes           []IndexEvidence    `json:"indexes"`
	Plans             []QueryPlan        `json:"plans"`
}

func sqlScope() LocalSQLEvidence {
	return LocalSQLEvidence{Scope: "fixed representative read SQL over the local fixture, not traced handler SQL; EXPLAIN estimates only, no EXPLAIN ANALYZE execution/timings/buffers or required index choice; relationBytes includes table/TOAST/forks, indexBytes is all relation indexes"}
}

var evidenceRelations = []string{"assets", "collections", "listings", "market_order_members"}

func collectLocalEvidence(ctx context.Context, pool *pgxpool.Pool, spec fixtureSpec, wallets []string) (DatasetEvidence, LocalSQLEvidence, error) {
	dataset, evidence := datasetPlan(spec), sqlScope()
	var rows, policies, owners, maxOwned, dominant int64
	err := pool.QueryRow(ctx, `SELECT count(*),count(DISTINCT collection_policy_id),count(DISTINCT seller),COALESCE((SELECT max(n) FROM(SELECT count(*) n FROM listings WHERE run_id='local-load-fixture' GROUP BY seller) w),0),count(*) FILTER(WHERE collection_policy_id=$1) FROM listings WHERE run_id='local-load-fixture'`, fmt.Sprintf("%056x", 100)).Scan(&rows, &policies, &owners, &maxOwned, &dominant)
	if err != nil {
		return dataset, evidence, errors.New("local dataset unavailable")
	}
	dataset.ObservedSyntheticListings, dataset.ObservedPolicies, dataset.ObservedWallets, dataset.MaxWalletListings, dataset.DominantPolicyRows = &rows, &policies, &owners, &maxOwned, &dominant
	dataset.ObservedVenues = map[string]int64{}
	venues, err := pool.Query(ctx, `SELECT body->>'venue',count(*) FROM listings WHERE run_id='local-load-fixture' GROUP BY body->>'venue' ORDER BY 1`)
	if err != nil {
		return dataset, evidence, errors.New("local distribution unavailable")
	}
	for venues.Next() {
		var name string
		var count int64
		if venues.Scan(&name, &count) != nil || !knownVenue(name) || len(dataset.ObservedVenues) >= 4 || count <= 0 {
			venues.Close()
			return dataset, evidence, errors.New("local distribution differs")
		}
		dataset.ObservedVenues[name] = count
	}
	err = venues.Err()
	venues.Close()
	if err != nil || !datasetMatches(spec, dataset) {
		return dataset, evidence, errors.New("local dataset differs")
	}
	// Fixed relation names only. Local planner statistics do not alter protected
	// economic rows and are not settings or evidence from a native target.
	for _, relation := range evidenceRelations {
		if _, err = pool.Exec(ctx, "ANALYZE "+relation); err != nil {
			return dataset, evidence, errors.New("local statistics unavailable")
		}
		evidence.AnalyzedRelations = append(evidence.AnalyzedRelations, relation)
		var item RelationEvidence
		if err = pool.QueryRow(ctx, `SELECT c.relname,pg_table_size(c.oid),pg_indexes_size(c.oid),pg_total_relation_size(c.oid),c.reltuples::double precision FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('catalogue','application') AND c.relname=$1 AND c.relkind='r'`, relation).Scan(&item.Name, &item.RelationBytes, &item.IndexBytes, &item.TotalBytes, &item.EstimatedRows); err != nil || item.RelationBytes < 0 || item.IndexBytes < 0 || item.TotalBytes < 0 || !finiteNonnegative(item.EstimatedRows) {
			return dataset, evidence, errors.New("local relation evidence unavailable")
		}
		evidence.Relations = append(evidence.Relations, item)
	}
	indexes, err := pool.Query(ctx, `SELECT i.relname,t.relname,pg_relation_size(i.oid),x.indisready,x.indisvalid FROM pg_index x JOIN pg_class i ON i.oid=x.indexrelid JOIN pg_class t ON t.oid=x.indrelid JOIN pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname IN('catalogue','application') AND t.relname=ANY($1::text[]) ORDER BY t.relname,i.relname`, evidenceRelations)
	if err != nil {
		return dataset, evidence, errors.New("local index evidence unavailable")
	}
	allowedIndexes := map[string]bool{}
	for indexes.Next() {
		var item IndexEvidence
		if indexes.Scan(&item.Name, &item.Relation, &item.Bytes, &item.Ready, &item.Valid) != nil || !safeIdentifier(item.Name) || !knownRelation(item.Relation) || item.Bytes < 0 || len(evidence.Indexes) >= 128 {
			indexes.Close()
			return dataset, evidence, errors.New("local index evidence differs")
		}
		allowedIndexes[item.Name] = true
		evidence.Indexes = append(evidence.Indexes, item)
	}
	err = indexes.Err()
	indexes.Close()
	if err != nil {
		return dataset, evidence, errors.New("local index evidence unavailable")
	}
	for _, query := range representativeQueries(spec, wallets) {
		var raw []byte
		if pool.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+query.sql, query.args...).Scan(&raw) != nil {
			return dataset, evidence, errors.New("local representative plan unavailable")
		}
		nodes, err := summarizePlan(raw, allowedIndexes)
		if err != nil {
			return dataset, evidence, err
		}
		evidence.Plans = append(evidence.Plans, QueryPlan{ID: query.id, Nodes: nodes})
	}
	evidence.Available = true
	return dataset, evidence, nil
}

func knownVenue(name string) bool {
	for _, venue := range fixtureVenues {
		if venue == name {
			return true
		}
	}
	return false
}

func datasetMatches(spec fixtureSpec, d DatasetEvidence) bool {
	if d.ObservedSyntheticListings == nil || *d.ObservedSyntheticListings != int64(spec.rows) || d.ObservedPolicies == nil || *d.ObservedPolicies != int64(spec.policies) || d.ObservedWallets == nil || *d.ObservedWallets != int64(spec.wallets) || d.MaxWalletListings == nil || *d.MaxWalletListings != int64(spec.rows/spec.wallets) || d.DominantPolicyRows == nil || *d.DominantPolicyRows != int64(spec.dominantRows) || len(d.ObservedVenues) != 4 {
		return false
	}
	want := map[string]int64{}
	for i := 0; i < spec.rows; i++ {
		want[spec.venue(i)]++
	}
	for name, count := range want {
		if d.ObservedVenues[name] != count {
			return false
		}
	}
	return true
}

type representativeQuery struct {
	id, sql string
	args    []any
}

func representativeQueries(spec fixtureSpec, wallets []string) []representativeQuery {
	return []representativeQuery{
		{"ordered-head", `SELECT id FROM listings WHERE chain='cardano' AND listed_at_ms>=1000 AND listed_at_ms<=2000 AND seller<>'' AND price_num>0 AND price_num=trunc(price_num) AND price_num NOT IN ('NaN'::numeric,'Infinity'::numeric,'-Infinity'::numeric) ORDER BY listed_at_ms DESC,id LIMIT 5`, nil},
		{"deep-keyset", `SELECT id FROM listings WHERE chain='cardano' AND listed_at_ms>=1000 AND listed_at_ms<=2000 AND listed_at_ms<=1000 AND (listed_at_ms<1000 OR id>$1) ORDER BY listed_at_ms DESC,id LIMIT 5`, []any{"load-" + spec.number(spec.rows*3/4)}},
		{"sparse-name", `SELECT id FROM listings WHERE chain='cardano' AND listed_at_ms>=1000 AND listed_at_ms<=2000 AND body->>'name' ILIKE $1 ORDER BY listed_at_ms DESC,id LIMIT 5`, []any{"%LoadAsset" + spec.number(spec.rows-1) + "%"}},
		{"wallet-owner", `SELECT id FROM listings WHERE chain='cardano' AND seller=$1 ORDER BY listed_at_ms DESC,id LIMIT 500`, []any{wallets[len(wallets)-1]}},
	}
}

func safeIdentifier(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_' {
			return false
		}
	}
	return true
}

func knownRelation(s string) bool {
	for _, name := range evidenceRelations {
		if s == name {
			return true
		}
	}
	return false
}

func finiteNonnegative(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 }

func summarizePlan(raw []byte, indexes map[string]bool) ([]PlanNode, error) {
	if len(raw) == 0 || len(raw) > 64*1024 {
		return nil, errors.New("local plan exceeds bound")
	}
	type rawNode struct {
		Type     string            `json:"Node Type"`
		Relation string            `json:"Relation Name"`
		Index    string            `json:"Index Name"`
		Rows     *float64          `json:"Plan Rows"`
		Cost     *float64          `json:"Total Cost"`
		Plans    []json.RawMessage `json:"Plans"`
	}
	var roots []struct{ Plan json.RawMessage }
	if json.Unmarshal(raw, &roots) != nil || len(roots) != 1 {
		return nil, errors.New("local plan unavailable")
	}
	nodes := []PlanNode{}
	var walk func(json.RawMessage, int) error
	walk = func(raw json.RawMessage, depth int) error {
		var n rawNode
		allowed := "|Limit|Index Scan|Index Only Scan|Bitmap Heap Scan|Bitmap Index Scan|BitmapOr|BitmapAnd|Sort|Incremental Sort|Seq Scan|Nested Loop|Hash Join|Hash|Materialize|Aggregate|Group|Result|Subquery Scan|Append|Merge Append|Gather|Gather Merge|Memoize|Unique|Merge Join|"
		if json.Unmarshal(raw, &n) != nil || n.Type == "" || strings.Contains(n.Type, "|") || !strings.Contains(allowed, "|"+n.Type+"|") || (n.Relation != "" && !knownRelation(n.Relation)) || (n.Index != "" && !indexes[n.Index]) || n.Rows == nil || n.Cost == nil || !finiteNonnegative(*n.Rows) || !finiteNonnegative(*n.Cost) || depth > 12 || len(nodes) >= 64 {
			return errors.New("local plan differs")
		}
		nodes = append(nodes, PlanNode{n.Type, n.Relation, n.Index, *n.Rows, *n.Cost})
		for _, child := range n.Plans {
			if err := walk(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(roots[0].Plan, 0); err != nil {
		return nil, err
	}
	return nodes, nil
}
