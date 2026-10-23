package indexer

import (
	"context"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func documentHasPolicy(d store.Document, wanted string) bool {
	for _, policy := range store.MarketDocumentPolicies(d) {
		if policy == wanted {
			return true
		}
	}
	return false
}

func refreshMarketDocument(ctx context.Context, tx pgx.Tx, d store.Document) error {
	for _, policy := range store.MarketDocumentPolicies(d) {
		if err := store.RefreshMarketCollection(ctx, tx, policy); err != nil {
			return err
		}
	}
	return nil
}

func copyOrderEvent(out, source store.Document) {
	if manifest := store.MarketOrderDocument(source); manifest != nil {
		out["marketOrder"] = manifest
		out["orderId"] = store.String(manifest, "orderId")
		out["priceScope"] = "order"
	}
}

func orderEvidenceMembers(source store.Document, proof SpendEvidence) []cardano.Asset {
	manifest := store.MarketOrderDocument(source)
	if manifest == nil || proof.OrderID == "" || proof.OrderID != store.String(manifest, "orderId") || len(proof.Members) == 0 || len(proof.Members) > 256 {
		return nil
	}
	members := append([]cardano.Asset(nil), proof.Members...)
	sort.Slice(members, func(i, j int) bool { return members[i].Unit < members[j].Unit })
	for i, asset := range members {
		amount, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !cardano.Unit.MatchString(asset.Unit) || asset.Unit != strings.ToLower(asset.Unit) || len(asset.Quantity) > 24 || !ok || amount.Cmp(maxNativeEconomicQuantity) > 0 || amount.Sign() <= 0 || amount.String() != asset.Quantity || i > 0 && members[i-1].Unit == asset.Unit {
			return nil
		}
	}
	return members
}

// An aggregate event is admitted only by the complete protocol settlement proof.
// A representative output cannot prove delivery of all members of an order.
func aggregateSpendEvent(hash, stamp string, source store.Document, proof SpendEvidence, offer bool) store.Document {
	manifest := store.MarketOrderDocument(source)
	if manifest == nil {
		return nil
	}
	if proof.Action == "accept-unpriced" && offer {
		if members := orderEvidenceMembers(source, proof); len(members) > 0 && proof.PriceLovelace == "" && len(proof.PriceAssets) == 0 {
			event := store.Document{"id": "accept:" + hash + ":" + proof.OrderID, "venue": source["venue"], "chain": "cardano", "kind": "accept", "at": stamp, "txHash": hash, "policyId": source["policyId"], "unit": members[0].Unit, "members": members, "offerKind": source["kind"]}
			copyOrderEvent(event, source)
			return event
		}
	}
	if proof.Action == "raw-swap" && offer && proof.OrderID == store.String(manifest, "orderId") && proof.TargetSourceOrder != nil && len(proof.Members) == 0 {
		event := store.Document{"id": "accept:" + hash + ":" + proof.OrderID, "venue": source["venue"], "chain": "cardano", "kind": "accept", "at": stamp, "txHash": hash, "policyId": source["policyId"], "unit": proof.Unit, "amountLovelace": "0", "amountAssets": proof.PriceAssets, "targetSourceOrder": proof.TargetSourceOrder, "offerKind": "asset"}
		copyOrderEvent(event, source)
		return event
	}
	if proof.Action == "redeem-activity" && proof.OrderID == store.String(manifest, "orderId") && offer {
		event := store.Document{"id": "redeem-activity:" + hash + ":" + proof.OrderID, "venue": source["venue"], "chain": "cardano", "kind": "redeem-activity", "at": stamp, "txHash": hash, "policyId": source["policyId"], "unit": offerUnit(source), "amountLovelace": "0", "amountAssets": proof.PriceAssets}
		copyOrderEvent(event, source)
		return event
	}
	if proof.Action == "update-auction" && proof.OrderID == store.String(manifest, "orderId") && !offer {
		event := store.Document{"id": "update-auction:" + hash + ":" + proof.OrderID, "venue": source["venue"], "chain": "cardano", "kind": "update-auction", "at": stamp, "txHash": hash, "policyId": source["collectionPolicyId"], "unit": listingUnit(source), "name": source["name"], "image": source["image"], "amountLovelace": "0"}
		copyOrderEvent(event, source)
		return event
	}
	if proof.Action == "offer-source" && proof.OrderID == store.String(manifest, "orderId") {
		return nil
	}
	amountKey, policyKey, kind, action := "priceLovelace", "collectionPolicyId", "unlist", "buy"
	if offer {
		amountKey, policyKey, kind, action = "amountLovelace", "policyId", "cancel", "accept"
	}
	event := store.Document{"venue": source["venue"], "chain": "cardano", "at": stamp, "txHash": hash, "policyId": source[policyKey], "unit": listingUnit(source), "name": source["name"], "image": source["image"], "amountLovelace": source[amountKey]}
	copyOrderEvent(event, source)
	if offer {
		event["offerKind"] = source["kind"]
		event["unit"] = offerUnit(source)
	}
	price, validPrice := new(big.Int).SetString(proof.PriceLovelace, 10)
	if members := orderEvidenceMembers(source, proof); proof.Action == action && len(members) > 0 && validPrice && price.Sign() >= 0 && price.String() == proof.PriceLovelace && proofConsideration(proof, nil) {
		kind = "sale"
		if offer {
			kind = "accept"
		}
		event["members"] = members
		event["unit"] = members[0].Unit
		event["amountLovelace"] = proof.PriceLovelace
		if validNativeConsideration(proof.PriceAssets) {
			event["amountAssets"] = append([]cardano.Asset(nil), proof.PriceAssets...)
		}
	}
	event["kind"] = kind
	event["id"] = kind + ":" + hash + ":" + store.String(manifest, "orderId")
	return event
}

func saleFromEvent(hash string, at time.Time, event store.Document) store.Document {
	// A proven fill with unavailable financial attribution remains activity only.
	// Missing prices are never zero-price sales or inferred from source escrow.
	price, valid := new(big.Int).SetString(store.String(event, "amountLovelace"), 10)
	if !valid || price.Sign() < 0 || price.String() != store.String(event, "amountLovelace") {
		return nil
	}
	unit := store.String(event, "unit")
	if !cardano.Unit.MatchString(unit) {
		return nil
	}
	policy, quantity := unit[:56], "1"
	id := "sale:" + hash + ":" + unit
	var members []cardano.Asset
	if orderID := store.String(event, "orderId"); orderID != "" {
		// Events carry typed members; normalize once at this document boundary.
		proof := SpendEvidence{OrderID: orderID}
		if raw, ok := event["members"].([]cardano.Asset); ok {
			proof.Members = raw
		}
		members = orderEvidenceMembers(event, proof)
		if len(members) == 0 {
			return nil
		}
		id = "sale:" + hash + ":" + orderID
		unit, policy, quantity = members[0].Unit, members[0].Unit[:56], members[0].Quantity
		for _, asset := range members[1:] {
			if asset.Unit[:56] != policy {
				// Cross-policy value remains one unallocated global total.
				policy = ""
				break
			}
		}
	}
	sale := store.Document{"id": id, "venue": event["venue"], "chain": "cardano", "asset": store.Document{"unit": unit, "policyId": unit[:56], "assetName": unit[56:], "quantity": quantity}, "name": event["name"], "image": event["image"], "priceLovelace": event["amountLovelace"], "collectionPolicyId": policy, "soldAt": at.Format(time.RFC3339), "soldAtMs": at.UnixMilli()}
	if len(members) > 0 {
		copyOrderEvent(sale, event)
		sale["members"] = members
	}
	if event["amountAssets"] != nil {
		sale["priceAssets"] = event["amountAssets"]
	}
	return sale
}
