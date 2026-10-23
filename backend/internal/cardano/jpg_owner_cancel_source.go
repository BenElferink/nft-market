package cardano

import "math/big"

// ParseJPGOwnerCancelSource retains the two advertised source shapes. An ADA
// offer's requested targets are obligations, never owned or returned NFT assets.
func ParseJPGOwnerCancelSource(source UTxO, network string) (*JPGGeneralValue, error) {
	if len(source.Assets) > 0 {
		return ParseJPGPairedSource(source, network)
	}
	offer, err := ParseJPGValueOffer(source, network)
	if err != nil {
		return nil, err
	}
	return &JPGGeneralValue{Manifest: offer.Manifest, Labels: append([]string{}, offer.Labels...), Price: new(big.Int).Set(offer.Price)}, nil
}
