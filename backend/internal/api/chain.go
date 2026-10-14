package api

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"net/http"
	"strings"
)

func (s *Server) protocol(r *http.Request) (any, error) {
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	return s.Provider.Protocol(r.Context())
}

func (s *Server) chainContext(r *http.Request) (any, error) {
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	return s.Provider.ChainContext(r.Context())
}
func (s *Server) utxos(r *http.Request) (any, error) {
	var q struct {
		Address   string        `json:"address,omitempty"`
		Addresses []string      `json:"addresses,omitempty"`
		Unit      string        `json:"unit,omitempty"`
		Refs      []cardano.Ref `json:"refs,omitempty"`
	}
	if err := readJSON(r, &q, 40000); err != nil {
		return nil, err
	}
	count := 0
	if q.Address != "" {
		count++
	}
	if q.Unit != "" {
		count++
	}
	if q.Refs != nil {
		count++
	}
	if q.Addresses != nil {
		count++
	}
	if count != 1 {
		return nil, invalid("Specify exactly one UTxO query.")
	}
	if q.Addresses != nil {
		if len(q.Addresses) < 1 || len(q.Addresses) > 200 {
			return nil, invalid("Invalid wallet address count.")
		}
		seen := map[string]bool{}
		for _, address := range q.Addresses {
			if _, err := cardano.Address(address, s.Config.Public.Network, false); err != nil || seen[address] {
				return nil, invalid("Invalid or duplicate wallet address.")
			}
			seen[address] = true
		}
	}
	if q.Refs != nil {
		if len(q.Refs) > 200 {
			return nil, invalid("Too many output references.")
		}
		for i := range q.Refs {
			q.Refs[i].TxHash = strings.ToLower(q.Refs[i].TxHash)
			ref := q.Refs[i]
			if !cardano.Hash.MatchString(ref.TxHash) || ref.Index > 65535 {
				return nil, invalid("Invalid output reference.")
			}
		}
	}
	q.Unit = strings.ToLower(q.Unit)
	if q.Refs != nil && len(q.Refs) == 0 {
		return []cardano.UTxO{}, nil
	}
	if q.Unit != "" && !cardano.Unit.MatchString(q.Unit) {
		return nil, invalid("Invalid asset unit.")
	}
	if q.Address != "" {
		if _, err := cardano.Address(q.Address, s.Config.Public.Network, false); err != nil {
			return nil, invalid("Address network mismatch.")
		}
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	if q.Addresses != nil {
		return s.Provider.ResolveAddresses(r.Context(), q.Addresses)
	}
	if q.Refs != nil {
		if len(q.Refs) > 200 {
			return nil, invalid("Too many output references.")
		}
		return s.Provider.Resolve(r.Context(), q.Refs)
	}
	if q.Unit != "" {
		if !cardano.Unit.MatchString(q.Unit) {
			return nil, invalid("Invalid asset unit.")
		}
		return s.Provider.ByUnit(r.Context(), q.Unit)
	}
	if _, err := cardano.Address(q.Address, s.Config.Public.Network, false); err != nil {
		return nil, invalid("Address network mismatch.")
	}
	return s.Provider.UTxOs(r.Context(), q.Address, "")
}
func (s *Server) datum(r *http.Request) (any, error) {
	h := r.PathValue("hash")
	if !cardano.Hash.MatchString(h) {
		return nil, invalid("Invalid datum hash.")
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	d, err := s.Provider.Datum(r.Context(), h)
	return store.Document{"cbor": d}, err
}
func (s *Server) script(r *http.Request) (any, error) {
	h := r.PathValue("hash")
	if !cardano.Policy.MatchString(h) {
		return nil, invalid("Invalid script hash.")
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	return s.Provider.Script(r.Context(), h)
}
func (s *Server) evaluate(r *http.Request) (any, error) {
	var q struct {
		CBOR string `json:"cbor"`
	}
	if err := readJSON(r, &q, 210000); err != nil {
		return nil, err
	}
	if _, err := cardano.ParseTransaction(q.CBOR); err != nil {
		return nil, invalid("Invalid transaction CBOR.")
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	return s.Provider.Evaluate(r.Context(), q.CBOR)
}
func (s *Server) transactionStatus(r *http.Request) (any, error) {
	hash := r.PathValue("hash")
	if !cardano.Hash.MatchString(hash) {
		return nil, invalid("Invalid transaction hash.")
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	rows, err := s.Provider.Matches(r.Context(), "*@"+hash, nil)
	if err != nil {
		return nil, err
	}
	confirmed := false
	slot := int64(0)
	for _, row := range rows {
		if row.TxHash != hash {
			return nil, unavailable("Invalid transaction lookup.")
		}
		if row.Created != nil {
			confirmed = true
			slot = row.Created.Slot
		}
	}
	return store.Document{"confirmed": confirmed, "txHash": strings.ToLower(hash), "slot": slot}, nil
}

// Kupo discovers the unique root; the node authenticates its current availability
// and inline sorted-list datum before any trading or signed owner write.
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

func (s *Server) recoverTransaction(r *http.Request) (any, error) {
	var body struct {
		CBOR string `json:"cbor"`
	}
	if err := readJSON(r, &body, 40000); err != nil {
		return nil, err
	}
	hash := strings.ToLower(r.PathValue("hash"))
	if !cardano.Hash.MatchString(hash) || len(body.CBOR) > 32768 {
		return nil, invalid("Invalid recovery transaction.")
	}
	tx, err := cardano.ParseTransaction(body.CBOR)
	if err != nil || tx.Hash != hash {
		return nil, invalid("Recovery body hash differs from the signed transaction.")
	}
	if err = s.verify(r.Context()); err != nil {
		return nil, err
	}
	expired, err := s.Provider.ExpiredUnspent(r.Context(), tx)
	if err != nil {
		return nil, err
	}
	return store.Document{"txHash": hash, "expiredUnspent": expired}, nil
}
