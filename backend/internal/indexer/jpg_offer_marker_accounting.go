package indexer

import (
	"bytes"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

// An exact legacy versioned proceeds marker is still a payment to the source
// owner. Count that self-owned ADA in financial net acquisition only after both
// original strict sources, the complete native transfer and the exact marker
// role qualify. No recipient padding is credited as either price or a fee.
func jpgOfferFinancialOutputs(offer cardano.UTxO, ask *cardano.UTxO, actor string, outputs map[uint32]cardano.UTxO) map[uint32]cardano.UTxO {
	if ask == nil {
		return outputs
	}
	oldAsk, askErr := cardano.DecodeForeignOrder(*ask, "mainnet")
	oldOffer, offerErr := cardano.DecodeForeignOrder(offer, "mainnet")
	if askErr != nil || offerErr != nil || oldAsk.Kind != "ask" || oldOffer.Kind == "ask" || oldAsk.JPGGeneralValue != nil || oldAsk.JPGValueAsk != nil || oldOffer.JPGValueOffer != nil || len(ask.Assets) != 1 || ask.Assets[0].Quantity != "1" {
		return outputs
	}
	// The old recognizer binds exact refund/proceeds roles to the original pair.
	// Its gross payout test cannot replace the caller's stronger native net proof
	// or the ordinary-input/actual-fee financial net check that follows.
	if proof := jpgV2OfferSettlement(oldOffer, offer, actor, oldAsk, ask, outputs, "mainnet"); proof.Action != "accept" {
		return outputs
	}
	tag, err := cardano.JPGV2PairProceedsTag(ask.Ref, offer.Ref)
	if err != nil {
		return outputs
	}
	marker := uint32(0)
	found := false
	for index, out := range outputs {
		if out.DatumType != "inline" {
			continue
		}
		data, e := cardano.AuthenticatedDatum(out)
		value, ok := data.([]byte)
		if e != nil || !ok || !bytes.Equal(value, tag) {
			continue
		}
		if found || out.Address != oldAsk.Seller || out.ReferenceScript != nil || len(out.Assets) != 0 || out.Quantity("lovelace").Cmp(big.NewInt(cardano.JPGV2PairSellerFloor)) != 0 {
			return outputs
		}
		marker, found = index, true
	}
	if !found {
		return outputs
	}
	qualified := make(map[uint32]cardano.UTxO, len(outputs))
	for index, out := range outputs {
		if index == marker {
			out.Datum, out.DatumHash, out.DatumType = nil, "", "none"
		}
		qualified[index] = out
	}
	return qualified
}
