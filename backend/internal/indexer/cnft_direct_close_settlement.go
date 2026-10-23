package indexer

import (
	"github.com/benelferink/nft-market/backend/internal/cardano"
)

// Configured exits preserve the complete original source and cannot establish
// an NFT sale. Deadline/authority and every source input come from history.
func (e *Engine) cnftDirectCloseProof(h *cnftHistoryEvidence, order *cardano.CNFTOrder, branch uint64, fields []any) SpendEvidence {
	none := SpendEvidence{}
	if order == nil || order.Direct == nil || len(fields) != 0 || branch != 2 && branch != 3 || len(h.Mints) != 0 || len(h.MintRedeemers) != 0 || len(h.Scripts) != 1 || len(h.Inputs) != len(h.Refs) {
		return none
	}
	action := "close"
	if branch == 3 {
		action = "emergency-close"
	}
	actor, err := cardano.FromKeys(h.Actor, "", "mainnet")
	if err != nil {
		return none
	}
	plan, err := cardano.PlanCNFTDirectSpend(h.Source, "mainnet", actor, action, "", cnftSlotMilliseconds(h.Validity.InvalidBefore), cnftSlotMilliseconds(h.Validity.InvalidAfter))
	if err != nil || !cnftValuePaid(h, plan) {
		return none
	}
	for _, u := range h.Inputs {
		if u.Ref != h.Source.Ref && cnftKey(u.Address) != h.Actor {
			return none
		}
	}
	_, sourceAssets := cardano.CNFTValueAssets(plan.SourceValue)
	if !cnftCoversNative(cnftNetValue(h, order.Owner, false, nil), sourceAssets) {
		return none
	}
	manifest, err := cardano.CNFTValueManifest(h.Source, order, nil, "")
	if err != nil {
		return none
	}
	exit := "unlist"
	if order.Kind != "ask" {
		exit = "cancel"
	}
	return SpendEvidence{Action: exit, OrderID: manifest.OrderID, PriceLovelace: "0"}
}
