package indexer

import (
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"math/big"
)

// Gross contractual payouts and net raw acquisitions are separate. Funding an
// output from the recipient's old ADA must not manufacture a peer exchange.
func tokenRiotRawPeerEvidence(ask cardano.UTxO, offer *cardano.UTxO, primary cardano.Ref, plan *cardano.TokenRiotCompletePlan, net func(string, string) *big.Int) (SpendEvidence, bool) {
	if offer == nil || len(ask.Assets) != 0 || len(offer.Assets) == 0 {
		return SpendEvidence{}, false
	}
	a, b, err := cardano.TokenRiotRawPeer(ask, *offer, "mainnet")
	if err != nil {
		return SpendEvidence{}, true
	}
	if primary == ask.Ref {
		return SpendEvidence{Action: "offer-source", OrderID: a.Manifest.OrderID}, true
	}
	if primary != offer.Ref {
		return SpendEvidence{}, true
	}
	received := net(b.Datum.Owner.Payment, "lovelace")
	required := new(big.Int).Set(ask.Quantity("lovelace"))
	for _, out := range plan.Outputs {
		if out.Label != "Venue fee" {
			continue
		}
		address, err := cardano.Address(out.Address, "mainnet", true)
		if err != nil {
			return SpendEvidence{}, true
		}
		if address.PaymentKeyHash().String() == b.Datum.Owner.Payment {
			required.Add(required, out.Lovelace)
		}
	}
	if received.Cmp(required) < 0 {
		return SpendEvidence{}, true
	}
	return SpendEvidence{Action: "raw-swap", OrderID: b.Manifest.OrderID, Unit: b.Manifest.Offered[0].Unit, PriceLovelace: "0", PriceAssets: append([]cardano.Asset{}, b.Manifest.Offered...), TargetSourceOrder: &a.Manifest}, true
}
