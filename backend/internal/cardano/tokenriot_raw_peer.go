package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
)

// C4 Offering:Complete and C7 Swappable:AcceptOfferRemove never inspect the
// Offering PaymentData. Retain bounded typed originals without converting them
// to ledger prices. The target reference and signed nonzero flag remain used
// fields and are independently checked by the coupled planner.
func tokenRiotTypedOffering(v any) (*TokenRiotDatum, error) {
	f, ok := tokenRiotFields(v, 2, 4)
	if !ok {
		return nil, errors.New("unsupported typed Token Riot Offering")
	}
	owner, ownerOK := tokenRiotPayTo(f[0])
	target, targetOK := tokenRiotRef(f[1])
	flagFields, flagOK := tokenRiotFields(f[2], 0, 1)
	p, paymentOK := tokenRiotFields(f[3], 0, 4)
	if !ownerOK || !targetOK || !flagOK || !paymentOK {
		return nil, errors.New("invalid typed Token Riot Offering fields")
	}
	signed := func(v any) *big.Int {
		n := integer(v)
		if n == nil || n.BitLen() > 256 {
			return nil
		}
		return n
	}
	bytes := func(v any) ([]byte, bool) { b, ok := v.([]byte); return b, ok && len(b) <= 4096 }
	flag, amount, anyToken := signed(flagFields[0]), signed(p[2]), signed(p[3])
	policy, policyOK := bytes(p[0])
	name, nameOK := bytes(p[1])
	if flag == nil || amount == nil || anyToken == nil || !policyOK || !nameOK {
		return nil, errors.New("invalid typed Token Riot Offering records")
	}
	return &TokenRiotDatum{RecoveryTerms: true, Kind: "offer", Owner: owner, Target: target, Flag: flag, Payment: TokenRiotPayment{PolicyID: hex.EncodeToString(policy), AssetName: hex.EncodeToString(name), Amount: amount, AnyToken: anyToken}}, nil
}

// An ADA-only Swappable is an original protocol peer, never an NFT Listing.
// The complete C7/C4 planner proves the two sources, actor, nonzero exit flag,
// timelock, configuration and full Value delivery. No flat-rate buy is implied.
func TokenRiotRawPeer(ask, offer UTxO, network string) (*TokenRiotValueOrder, *TokenRiotValueOrder, error) {
	if len(ask.Assets) != 0 || len(offer.Assets) == 0 || ask.Quantity("lovelace").Sign() <= 0 {
		return nil, nil, errors.New("Token Riot raw peer requires ADA-only Swappable and native Offering")
	}
	a, err := ParseTokenRiotValueOrder(ask, nil, network)
	if err != nil {
		return nil, nil, err
	}
	b, err := ParseTokenRiotValueOrder(offer, &ask, network)
	if err != nil {
		return nil, nil, err
	}
	if a.Datum.Kind != "ask" || b.Datum.Kind != "offer" || b.Datum.Flag.Sign() == 0 || a.Datum.Owner.Payment == b.Datum.Owner.Payment {
		return nil, nil, errors.New("Token Riot raw peer requires a distinct existing nonzero-flag Offering")
	}
	return a, b, nil
}
