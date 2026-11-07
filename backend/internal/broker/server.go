// Package broker exposes named, bounded ledger capabilities over private mTLS.
// Provider endpoints, credentials and arbitrary JSON-RPC are never wire inputs.
package broker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

const maxRequest = 128000
const maxResponse = 8000000
const budgetHeader = "X-Aggro-Work-Remaining"
const classHeader = "X-Aggro-Admission-Class"
const allowanceHeader = "X-Aggro-Work-Allowance"

// Server's Provider is local and owns shared SQL admission. Handler still checks
// verified identity when mounted without the outer TLS listener by mistake.
type Server struct {
	Provider   provider.Remote
	Activation config.Activation
	Network    string
	active     atomic.Int32
}

func (s *Server) Handler() http.Handler {
	return serviceauth.Allow(http.HandlerFunc(s.serve), serviceauth.API, serviceauth.Authorizer)
}

type refsRequest struct {
	Refs []cardano.Ref `json:"refs"`
}
type addressesRequest struct {
	Addresses []string `json:"addresses"`
}
type addressRequest struct {
	Address string `json:"address"`
	Unit    string `json:"unit"`
}
type unitRequest struct {
	Unit string `json:"unit"`
}
type hashRequest struct {
	Hash string `json:"hash"`
}
type cborRequest struct {
	CBOR string `json:"cbor"`
}
type pointRequest struct {
	Point provider.Point `json:"point"`
}
type holderRequest struct {
	Refs    []cardano.Ref    `json:"refs"`
	History []provider.Point `json:"history"`
}
type holderResponse struct {
	Outputs []cardano.UTxO `json:"outputs"`
	Point   provider.Point `json:"point"`
}

func decode(r *http.Request, out any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxRequest+1))
	if err != nil || len(raw) > maxRequest {
		return errInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	d.UseNumber()
	if err = d.Decode(out); err != nil {
		return errInvalid
	}
	if d.Decode(new(any)) != io.EOF {
		return errInvalid
	}
	return nil
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.active.Add(1) > 16 {
		s.active.Add(-1)
		writeError(w, provider.AdmissionError{RetryAfter: time.Second})
		return
	}
	defer s.active.Add(-1)
	if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		http.Error(w, "named POST operation required", http.StatusMethodNotAllowed)
		return
	}
	role, err := serviceauth.Identity(r.TLS)
	if err != nil {
		http.Error(w, "private service identity denied", http.StatusForbidden)
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/v1/")
	if op == r.URL.Path || strings.Contains(op, "/") {
		http.NotFound(w, r)
		return
	}
	if op == "owner-snapshot" && role != serviceauth.API {
		writeError(w, errDenied)
		return
	}
	if op == "submit" {
		if role != serviceauth.Authorizer {
			writeError(w, errDenied)
			return
		}
		if err = s.Activation.RequireLive(); err != nil {
			writeError(w, err)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	if role == serviceauth.API {
		class := provider.AdmissionPublic
		if raw := r.Header.Get(classHeader); raw != "" {
			n, e := strconv.Atoi(raw)
			if e != nil || n < int(provider.AdmissionTransaction) || n > int(provider.AdmissionPublic) || n == int(provider.AdmissionStartup) {
				writeError(w, errInvalid)
				return
			}
			class = provider.AdmissionClass(n)
		}
		allowance, e := strconv.ParseInt(r.Header.Get(allowanceHeader), 10, 64)
		if e != nil || allowance < 1 || allowance > 64 {
			writeError(w, provider.ErrPublicBudget)
			return
		}
		ctx = provider.WithPublicBudgetLimit(provider.WithAdmissionClass(ctx, class), allowance)
	} else {
		ctx = provider.WithAdmissionClass(ctx, provider.AdmissionTransaction)
	}
	r = r.WithContext(ctx)
	if s.Provider == nil {
		writeError(w, provider.ErrAdmissionUnavailable)
		return
	}
	result, err := s.dispatch(ctx, op, r)
	if role == serviceauth.API {
		w.Header().Set(budgetHeader, strconv.FormatInt(provider.PublicBudgetRemaining(ctx), 10))
	}
	if err != nil {
		writeError(w, err)
		return
	}
	raw, err := json.Marshal(result)
	if err != nil || len(raw) > maxResponse {
		writeError(w, provider.ErrResponseTooLarge)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) addresses(v []string, required bool) bool {
	if len(v) > 200 || (required && len(v) == 0) {
		return false
	}
	for _, a := range v {
		if len(a) > 256 {
			return false
		}
		if _, e := cardano.Address(a, s.Network, false); e != nil {
			return false
		}
	}
	return true
}
func refs(v []cardano.Ref, limit int, required bool) bool {
	if len(v) > limit || (required && len(v) == 0) {
		return false
	}
	seen := map[cardano.Ref]bool{}
	for _, r := range v {
		if !cardano.Hash.MatchString(r.TxHash) || r.Index > 65535 || seen[r] {
			return false
		}
		seen[r] = true
	}
	return true
}
func point(p provider.Point) bool { return p.Slot > 0 && cardano.Hash.MatchString(p.Hash) }
func cbor(v string) bool {
	if len(v) == 0 || len(v) > 32768 {
		return false
	}
	_, e := cardano.Bytes(v)
	return e == nil
}

func (s *Server) dispatch(ctx context.Context, op string, r *http.Request) (any, error) {
	switch op {
	case "protocol", "tip", "clock":
		var q struct{}
		if decode(r, &q) != nil {
			return nil, errInvalid
		}
		switch op {
		case "protocol":
			return s.Provider.Protocol(ctx)
		case "tip":
			return s.Provider.Tip(ctx)
		default:
			return s.Provider.ChainContext(ctx)
		}
	case "verify", "resolve-addresses":
		var q addressesRequest
		if decode(r, &q) != nil || !s.addresses(q.Addresses, op != "verify") {
			return nil, errInvalid
		}
		if op == "verify" {
			return struct{}{}, s.Provider.Verify(ctx, q.Addresses)
		}
		return s.Provider.ResolveAddresses(ctx, q.Addresses)
	case "resolve", "by-ref":
		var q refsRequest
		if decode(r, &q) != nil || !refs(q.Refs, 200, op == "resolve") {
			return nil, errInvalid
		}
		if op == "resolve" {
			return s.Provider.Resolve(ctx, q.Refs)
		}
		return s.Provider.ByRef(ctx, q.Refs)
	case "utxos", "raw-utxos":
		var q addressRequest
		if decode(r, &q) != nil || !s.addresses([]string{q.Address}, true) || (q.Unit != "" && !cardano.Unit.MatchString(q.Unit)) {
			return nil, errInvalid
		}
		if op == "utxos" {
			return s.Provider.UTxOs(ctx, q.Address, q.Unit)
		}
		return s.Provider.RawUTxOs(ctx, q.Address, q.Unit)
	case "by-unit", "raw-by-unit", "owner-snapshot":
		var q unitRequest
		if decode(r, &q) != nil || !cardano.Unit.MatchString(q.Unit) {
			return nil, errInvalid
		}
		if op == "owner-snapshot" {
			return s.Provider.OwnerSnapshot(ctx, q.Unit)
		}
		if op == "by-unit" {
			return s.Provider.ByUnit(ctx, q.Unit)
		}
		return s.Provider.RawByUnit(ctx, q.Unit)
	case "datum", "script", "transaction-matches":
		var q hashRequest
		if decode(r, &q) != nil {
			return nil, errInvalid
		}
		if op == "script" {
			if !cardano.Policy.MatchString(q.Hash) {
				return nil, errInvalid
			}
			return s.Provider.Script(ctx, q.Hash)
		}
		if !cardano.Hash.MatchString(q.Hash) {
			return nil, errInvalid
		}
		if op == "datum" {
			return s.Provider.Datum(ctx, q.Hash)
		}
		return s.Provider.TransactionMatches(ctx, q.Hash)
	case "canonical-point":
		var q pointRequest
		if decode(r, &q) != nil || !point(q.Point) {
			return nil, errInvalid
		}
		return s.Provider.CanonicalPoint(ctx, q.Point)
	case "holder-snapshot":
		var q holderRequest
		if decode(r, &q) != nil || !refs(q.Refs, 4, true) || len(q.History) > 1 || (len(q.History) == 1 && !point(q.History[0])) {
			return nil, errInvalid
		}
		outputs, p, e := s.Provider.HolderSnapshot(ctx, q.Refs, q.History...)
		return holderResponse{outputs, p}, e
	case "evaluate", "submit", "expired-unspent":
		var q cborRequest
		if decode(r, &q) != nil || !cbor(q.CBOR) {
			return nil, errInvalid
		}
		if op == "evaluate" {
			return s.Provider.Evaluate(ctx, q.CBOR)
		}
		if op == "submit" {
			return s.Provider.Submit(ctx, q.CBOR)
		}
		tx, e := cardano.ParseTransaction(q.CBOR)
		if e != nil {
			return nil, errInvalid
		}
		return s.Provider.ExpiredUnspent(ctx, tx)
	default:
		return nil, errOperation
	}
}

var errInvalid = errors.New("invalid broker operation input")
var errDenied = errors.New("broker operation denied")
var errOperation = errors.New("unknown broker operation")
