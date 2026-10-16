package feeauthorizer

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func (s *Server) registryInitialized(ctx context.Context) (bool, error) {
	release := s.Config.Public.Release
	if release == nil {
		return false, nil
	}
	if err := cardano.VerifyRelease(release); err != nil {
		return false, unavailable("Invalid contract release.")
	}
	unit := release.Scripts["registry"].Hash + "414747524f5f5245474953545259"
	rows, err := s.Provider.ByUnit(ctx, unit)
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, nil
	}
	if len(rows) != 1 || rows[0].Address != release.Scripts["registry"].Address || rows[0].Quantity(unit).String() != "1" {
		return false, unavailable("Contract registry is ambiguous.")
	}
	current, err := s.Provider.Resolve(ctx, []cardano.Ref{rows[0].Ref})
	if err != nil {
		return false, err
	}
	if len(current) != 1 || current[0].Address != release.Scripts["registry"].Address || current[0].Quantity(unit).String() != "1" || current[0].DatumType != "inline" || !cardano.ValidRegistryThread(current[0].Datum) {
		return false, unavailable("Registry chain context is stale.")
	}
	return true, nil
}
