package cardano

import (
	"errors"
	"math/big"
)

type CNFTEscrowBatch struct {
	Plan      *CNFTPlan
	Orders    []*CNFTPlan
	Manifests []MarketOrderManifest
}

// Every original escrow keeps a complete source partition. BidMinter's Burn
// branch admits one flattened mint entry, so only its identical burns may merge.
func PlanCNFTEscrowBatch(sources []UTxO, network, ownerAddress string) (*CNFTEscrowBatch, error) {
	if len(sources) < 2 || len(sources) > 16 {
		return nil, errors.New("CNFT escrow cancellation needs two to sixteen explicit sources")
	}
	result := &CNFTEscrowBatch{}
	seen := map[Ref]bool{}
	var mint *CNFTMint
	for _, source := range sources {
		if seen[source.Ref] {
			return nil, errors.New("duplicate CNFT escrow source")
		}
		seen[source.Ref] = true
		p, e := PlanCNFTEscrowCancel(source, network, ownerAddress)
		if e != nil {
			return nil, e
		}
		if result.Plan == nil {
			copy := *p
			copy.Outputs = nil
			copy.Mint = nil
			copy.SourceTransfers = nil
			copy.SourceValue = CNFTValue{}
			copy.ForbiddenOutputPolicies = nil
			copy.RequiresSingleScriptInput = false
			result.Plan = &copy
		}
		if p.Owner != result.Plan.Owner || p.RequiredSigner != result.Plan.RequiredSigner {
			return nil, errors.New("CNFT escrow batch must share one authenticated owner")
		}
		for _, m := range p.Mint {
			if mint == nil {
				copy := m
				copy.Quantity = new(big.Int).Set(m.Quantity)
				mint = &copy
			} else {
				if mint.Policy != m.Policy || mint.Name != m.Name {
					return nil, errors.New("CNFT BidMinter cannot combine distinct burn entries")
				}
				mint.Quantity.Add(mint.Quantity, m.Quantity)
			}
		}
		result.Plan.SourceValue, e = cnftAggregateAdd(result.Plan.SourceValue, p.SourceValue)
		if e != nil {
			return nil, e
		}
		result.Plan.Outputs = append(result.Plan.Outputs, p.Outputs...)
		result.Plan.SourceTransfers = append(result.Plan.SourceTransfers, p.SourceTransfers...)
		result.Plan.ForbiddenOutputPolicies = append(result.Plan.ForbiddenOutputPolicies, p.ForbiddenOutputPolicies...)
		manifest, e := CNFTEscrowCancelManifest(source, p, ownerAddress)
		if e != nil {
			return nil, e
		}
		result.Manifests = append(result.Manifests, manifest)
		result.Orders = append(result.Orders, p)
	}
	if mint != nil {
		m, e := CNFTMintRequirement(mint.Policy, mint.Name, mint.Quantity)
		if e != nil {
			return nil, e
		}
		result.Plan.Mint = []CNFTMint{m}
	}
	return result, nil
}
func CNFTEscrowCancelManifest(source UTxO, p *CNFTPlan, ownerAddress string) (MarketOrderManifest, error) {
	if p == nil || p.Profile != "cnft-v3-escrow" || p.Action != "cancel" {
		return MarketOrderManifest{}, errors.New("escrow source needs its owner cancellation plan")
	}
	m := MarketOrderManifest{Network: "mainnet", Profile: p.Profile, MakerAuthority: p.Owner, RefundAddress: ownerAddress, Offered: []Asset{}, Obligations: []MarketOrderObligation{}, SourceAllocations: []MarketOrderSourceAllocation{}}
	for _, row := range p.SourceTransfers {
		m.SourceAllocations = append(m.SourceAllocations, MarketOrderSourceAllocation{Role: MarketOrderMaker, Address: ownerAddress, Value: cnftAuctionWireValue(row.Value)})
	}
	for _, burn := range p.Mint {
		m.SourceAllocations = append(m.SourceAllocations, MarketOrderSourceAllocation{Role: MarketOrderBurn, Value: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: burn.Policy + burn.Name, Quantity: new(big.Int).Neg(burn.Quantity).String()}}}})
	}
	return NewMarketOrderManifest(source, m)
}
