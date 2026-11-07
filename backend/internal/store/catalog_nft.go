package store

import "strings"

// Catalogue supply is the indexed outstanding quantity, not the quantity in a
// particular listing or UTxO. Unknown supply is not proof of a singleton.
func catalogueNFT(unit string, asset Document) bool {
	if len(unit) < 56 || String(asset, "quantity") != "1" {
		return false
	}
	name := strings.ToLower(unit[56:])
	for _, label := range []string{"000643b0", "0014df10", "001bc280"} {
		if strings.HasPrefix(name, label) {
			return false
		}
	}
	return true
}

// Raw orders remain resolvable with all their original members and payment
// quantities. They are not standalone NFT catalogue entries.
func catalogueCard(unit string, asset, card Document) bool {
	if MarketOrderDocument(card) != nil || String(card, "priceScope") == "order" {
		return true
	}
	if asset != nil {
		return catalogueNFT(unit, asset)
	}
	ref, _ := card["asset"].(map[string]any)
	return catalogueNFT(unit, ref)
}

func catalogueCards(unit string, asset Document, cards []Document) []Document {
	filtered := make([]Document, 0, len(cards))
	for _, card := range cards {
		if catalogueCard(unit, asset, card) {
			filtered = append(filtered, card)
		}
	}
	return filtered
}

// These fragments use fixed f (card) and a (catalogue asset) aliases. Raw order
// discovery requires known singleton supply; legacy listing-only NFTs keep the
// existing quantity-one fallback only when no catalogue row is present.
const catalogueCardNFTSQL = `CASE WHEN a.unit IS NOT NULL THEN a.quantity WHEN f.body ? 'marketOrder' THEN NULL ELSE f.body->'asset'->>'quantity' END='1'
 AND substring(lower(f.unit) from 57 for 8) NOT IN ('000643b0','0014df10','001bc280')`

const catalogueResolvableCardSQL = `(f.body ? 'marketOrder' OR f.body->>'priceScope'='order' OR (` + catalogueCardNFTSQL + `))`
