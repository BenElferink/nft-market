package admin

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Enrich only the returned identity page, never the unbounded policy population.
// These columns are already transactionally maintained by the catalog/indexer;
// count freshness cannot be inferred from collection/market update timestamps.
func enrichPipelinePolicies(ctx context.Context, tx pgx.Tx, nodes []PipelineNode) error {
	keys := []string{}
	indices := map[string][]int{}
	for i := range nodes {
		n := &nodes[i]
		if n.Kind != "policy" {
			continue
		}
		id, err := parsePipelineID(n.ID)
		if err != nil || id.Kind != "policy" {
			return ErrInvalidObservationRequest
		}
		if _, ok := indices[id.Key]; !ok {
			keys = append(keys, id.Key)
		}
		indices[id.Key] = append(indices[id.Key], i)
	}
	if len(keys) == 0 {
		return nil
	}
	if len(keys) > 100 {
		return ErrInvalidObservationRequest
	}
	for _, policyIndices := range indices {
		for _, i := range policyIndices {
			n := &nodes[i]
			if n.Metrics == nil {
				n.Metrics = map[string]*float64{}
			}
			if n.Details == nil {
				n.Details = map[string]any{}
			}
			n.Metrics["assetIdentities"] = nil
			n.Metrics["nftUnits"] = nil
			n.Metrics["assetUnits"] = nil
			n.Details["countsSource"] = "storedCatalog"
			n.Details["countsCompleteness"] = "unknown"
		}
	}
	rows, err := tx.Query(ctx, `SELECT key,asset_identities,nft_units,asset_units,catalog_complete FROM console_observe.pipeline_policy_evidence WHERE key=ANY($1::text[])`, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	number := func(v *int64) *float64 {
		if v == nil {
			return nil
		}
		f := float64(*v)
		return &f
	}
	for rows.Next() {
		var key string
		var identities, nfts, units *int64
		var complete *bool
		if err = rows.Scan(&key, &identities, &nfts, &units, &complete); err != nil {
			return err
		}
		completeness := "unknown"
		if complete != nil {
			if *complete {
				completeness = "complete"
			} else {
				completeness = "partial"
			}
		}
		for _, i := range indices[key] {
			nodes[i].Metrics["assetIdentities"] = number(identities)
			nodes[i].Metrics["nftUnits"] = number(nfts)
			nodes[i].Metrics["assetUnits"] = number(units)
			nodes[i].Details["countsCompleteness"] = completeness
		}
	}
	return rows.Err()
}
