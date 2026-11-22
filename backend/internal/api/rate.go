package api

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const (
	rateFresh      = 120 * time.Second // serve without refetching
	rateMaxStale   = time.Hour         // last good value is served this long when both sources fail
	rateRetryAfter = 30 * time.Second  // no refetch after both sources failed
	rateLogEvery   = 5 * time.Minute   // per-source failure log interval
	rateBudget     = 8 * time.Second   // whole refresh
	ratePrimary    = 4 * time.Second   // leaves the fallback the rest of the budget

	geckoURL    = "https://api.coingecko.com/api/v3/simple/price?ids=cardano&vs_currencies=usd"
	coinbaseURL = "https://api.coinbase.com/v2/prices/ADA-USD/spot"
)

func validRate(n float64) bool { return n > 0 && n <= 1000 && !math.IsNaN(n) && !math.IsInf(n, 0) }

// rateFailure names a failure without upstream text, so it is safe to log.
// provider.Client.Request sleeps through a 429 with 1, 2 and 4 s backoffs and,
// when the context ends mid-sleep, returns the bare context error. A transport
// timeout is always wrapped (safeTransportError), so a bare context error means
// the source was rate limiting us until the leg's deadline.
func rateFailure(err error) string {
	var status provider.HTTPError
	switch {
	case err == nil:
		return "invalid_rate"
	case errors.As(err, &status):
		return "http_" + strconv.Itoa(status.Status)
	case errors.Is(err, provider.ErrResponseTooLarge):
		return "too_large"
	case err == context.DeadlineExceeded || err == context.Canceled:
		return "rate_limited"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return "error"
}

// rateLog records one line per source per rateLogEvery. Caller holds rateMu.
func (s *Server) rateLog(source, class string) {
	if s.rateLogged == nil {
		s.rateLogged = map[string]time.Time{}
	}
	if time.Since(s.rateLogged[source]) < rateLogEvery {
		return
	}
	s.rateLogged[source] = time.Now()
	slog.Warn("ADA rate source failed", "source", source, "class", class)
}

func (s *Server) fetchRate(caller, ctx context.Context) (float64, bool) {
	var gecko struct {
		Cardano struct {
			USD float64 `json:"usd"`
		} `json:"cardano"`
	}
	primary, stop := context.WithTimeout(ctx, ratePrimary)
	err := s.Provider.Request(primary, "GET", geckoURL, "", nil, &gecko, 10000)
	class := rateFailure(err)
	stop()
	if err == nil && validRate(gecko.Cardano.USD) {
		delete(s.rateLogged, "coingecko")
		return gecko.Cardano.USD, true
	}
	if caller.Err() == nil {
		s.rateLog("coingecko", class)
	}
	var spot struct {
		Data struct {
			Amount   string `json:"amount"`
			Base     string `json:"base"`
			Currency string `json:"currency"`
		} `json:"data"`
	}
	err = s.Provider.Request(ctx, "GET", coinbaseURL, "", nil, &spot, 10000)
	if err == nil {
		if rate, perr := strconv.ParseFloat(spot.Data.Amount, 64); perr == nil && validRate(rate) && spot.Data.Base == "ADA" && spot.Data.Currency == "USD" {
			delete(s.rateLogged, "coinbase")
			return rate, true
		}
		err = nil
	}
	if caller.Err() == nil {
		s.rateLog("coinbase", rateFailure(err))
	}
	return 0, false
}

func (s *Server) rate(r *http.Request) (any, error) {
	if override := s.Config.ADAUSDOverride; override != "" {
		n, err := strconv.ParseFloat(override, 64)
		if err != nil || !validRate(n) {
			return nil, unavailable("ADA rate unavailable.")
		}
		return store.Document{"usdPerAda": n}, nil
	}
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	age := time.Since(s.rateUpdated)
	if age < rateFresh && validRate(s.rateValue) {
		return store.Document{"usdPerAda": s.rateValue}, nil
	}
	stale := func() (any, error) {
		if validRate(s.rateValue) && age < rateMaxStale {
			return store.Document{"usdPerAda": s.rateValue}, nil
		}
		return nil, unavailable("ADA rate unavailable.")
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if time.Now().Before(s.rateRetryAt) {
		return stale()
	}
	ctx, cancel := context.WithTimeout(r.Context(), rateBudget)
	defer cancel()
	rate, ok := s.fetchRate(r.Context(), ctx)
	if ok {
		s.rateValue, s.rateUpdated, s.rateRetryAt = rate, time.Now(), time.Time{}
		return store.Document{"usdPerAda": rate}, nil
	}
	// A caller that left mid-fetch says nothing about the sources.
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	s.rateRetryAt = time.Now().Add(rateRetryAfter)
	return stale()
}
