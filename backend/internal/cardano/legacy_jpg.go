package cardano

import (
	"errors"
	"math/big"
)

// This mainnet BuySell deployment predates JPG's payout-list interfaces. Its
// PlutusV1 program matches contracts-v1 commit 2113993ee7bca2c73551a092724c39fd647f1872
// with the applied marketplace payment key below; testdata retains that proof.
const LegacyJPGAddress = "addr1w999n67e86jn6xal07pzxtrmqynspgx0fwmcmpua4wc6yzsxpljz3"
const LegacyJPGScriptHash = "4a59ebd93ea53d1bbf7f82232c7b012700a0cf4bb78d879dabb1a20a"
const LegacyJPGMarketplaceKey = "70e60f3b5ea7153e0acc7a803e4401d44b8ed1bae1c7baaad1a62a72"

type LegacyJPGSale struct {
	Seller, Policy, AssetName, Royalty string
	Price, RoyaltyPerMille             *big.Int
}

// DecodeLegacyJPGSale requires the exact deployment and six-field NFTSale ABI.
// The fifth field is a royalty payment key, never a seller stake credential.
func DecodeLegacyJPGSale(u UTxO, network string) (*LegacyJPGSale, error) {
	if network != "mainnet" || u.Address != LegacyJPGAddress {
		return nil, errors.New("unsupported legacy JPG deployment")
	}
	v, err := Datum(u.Datum)
	if err != nil {
		return nil, err
	}
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 6 {
		return nil, errors.New("invalid legacy JPG NFTSale datum")
	}
	s := &LegacyJPGSale{Seller: hexField(f[0], 28), Price: integer(f[1]), Policy: hexField(f[2], 28), Royalty: hexField(f[4], 28), RoyaltyPerMille: integer(f[5])}
	name, validName := f[3].([]byte)
	if !validName || len(name) > 32 || s.Seller == "" || s.Policy == "" || s.Royalty == "" || s.Price == nil || s.Price.Sign() <= 0 || s.RoyaltyPerMille == nil || s.RoyaltyPerMille.Sign() < 0 || s.RoyaltyPerMille.Cmp(big.NewInt(1000)) > 0 {
		return nil, errors.New("invalid legacy JPG NFTSale fields")
	}
	s.AssetName = hexField(name, -1)
	unit := s.Policy + s.AssetName
	count := 0
	for _, asset := range u.Assets {
		if asset.Unit == unit {
			count++
			if asset.Quantity != "1" {
				return nil, errors.New("legacy JPG sale must lock one NFT")
			}
		}
	}
	if count != 1 || !IsNFT(unit, "1") {
		return nil, errors.New("legacy JPG datum does not identify its NFT")
	}
	return s, nil
}
