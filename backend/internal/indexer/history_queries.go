package indexer

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func (e *Engine) matchesThrough(ctx context.Context, pattern string, q url.Values, through int64) ([]provider.Match, error) {
	if !e.historyEnabled() {
		return e.Provider.MatchesThrough(ctx, pattern, q, through)
	}
	_, err := e.historyPoint(ctx)
	if err != nil {
		return nil, err
	}
	covered, err := e.historyCoveredSlot(ctx)
	if err != nil {
		return nil, err
	}
	if covered < through {
		return nil, provider.ErrIndexBehind
	}
	return e.historyMatches(ctx, pattern, q)
}
func (e *Engine) historyDatum(ctx context.Context, hash string) (string, error) {
	if e.historyEnabled() {
		var datum string
		err := e.DB.Pool.QueryRow(ctx, `SELECT cbor FROM chain_history_datums WHERE hash=$1`, hash).Scan(&datum)
		if err == nil {
			return datum, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	return e.Provider.Datum(ctx, hash)
}
func (e *Engine) matches(ctx context.Context, pattern string, q url.Values) ([]provider.Match, error) {
	if e.historyEnabled() {
		return e.historyMatches(ctx, pattern, q)
	}
	return e.Provider.Matches(ctx, pattern, q)
}
func (e *Engine) historyMatches(ctx context.Context, pattern string, q url.Values) ([]provider.Match, error) {
	// Only private indexer call sites may select these fixed query forms. This
	// is not a public arbitrary SQL/filter endpoint.
	for key := range q {
		switch key {
		case "created_after", "created_before", "spent_after", "spent_before", "spent", "unspent":
		default:
			return nil, errors.New("unsupported local history filter")
		}
	}
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return nil, err
	}
	if strings.HasPrefix(pattern, "*@") {
		hash := strings.TrimPrefix(pattern, "*@")
		if !cardano.Hash.MatchString(hash) {
			return nil, errors.New("invalid historical transaction")
		}
		var produced []provider.Match
		if err = tx.QueryRow(ctx, `SELECT outputs FROM chain_history_transactions WHERE transaction_id=$1`, hash).Scan(&produced); err != nil {
			return nil, err
		}
		// Reflect subsequent consumption of watched continuations from this same
		// snapshot. Other transaction outputs are settlement evidence only.
		for i := range produced {
			var current provider.Match
			err = tx.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, produced[i].UTxO().Ref.String()).Scan(&current)
			if err == nil {
				produced[i] = current
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
		return produced, nil
	}
	validAddress := false
	for _, v := range e.Watch() {
		if v.Address == pattern {
			validAddress = true
		}
	}
	if !validAddress {
		return nil, errors.New("history query requires a configured venue address")
	}
	sql := `SELECT body FROM chain_history_outputs WHERE address=$1`
	args := []any{pattern}
	for _, filter := range []struct{ key, column, op string }{{"created_after", "created_slot", ">="}, {"created_before", "created_slot", "<="}, {"spent_after", "spent_slot", ">="}, {"spent_before", "spent_slot", "<="}} {
		if q.Has(filter.key) {
			n, err := strconv.ParseInt(q.Get(filter.key), 10, 64)
			if err != nil || n < 0 {
				return nil, errors.New("invalid history slot filter")
			}
			args = append(args, n)
			sql += " AND " + filter.column + filter.op + "$" + strconv.Itoa(len(args))
		}
	}
	if q.Has("spent") {
		sql += " AND spent_slot IS NOT NULL"
	}
	if q.Has("unspent") {
		sql += " AND spent_slot IS NULL"
	}
	rows, err := tx.Query(ctx, sql+" ORDER BY outref LIMIT 20001", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []provider.Match{}
	bytes := 0
	for rows.Next() {
		var m provider.Match
		if err = rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
		bytes += len(store.JSON(m))
		if len(out) > 20000 || bytes > 8000000 {
			return nil, provider.ErrMatchOverflow
		}
	}
	return out, rows.Err()
}

func (e *Engine) marketLiveRef(ctx context.Context, ref cardano.Ref) ([]cardano.UTxO, error) {
	if e.historyEnabled() {
		return e.Provider.Resolve(ctx, []cardano.Ref{ref})
	}
	return e.Provider.ByRef(ctx, []cardano.Ref{ref})
}

func (e *Engine) historyCoveredSlot(ctx context.Context) (int64, error) {
	var slot int64
	err := e.DB.Pool.QueryRow(ctx, `SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano'`).Scan(&slot)
	return slot, err
}
func (e *Engine) indexedTip(ctx context.Context, patterns []string) (int64, error) {
	if !e.historyEnabled() {
		return e.Provider.IndexedTip(ctx, patterns)
	}
	if _, err := e.historyPoint(ctx); err != nil {
		return 0, err
	}
	return e.historyCoveredSlot(ctx)
}
