package config

import (
	"errors"
	"os"
)

// ErrMarketInactive is a known pre-dispatch denial, never an ambiguous submission.
var ErrMarketInactive = errors.New("market activation is disabled")

// Activation is explicit process configuration, independent of key, release and
// registry readiness. Its zero value denies all transaction signing/submission.
// Load once at startup; changing the environment requires restarting each role.
type Activation struct {
	MarketIsLive bool
}

func (a Activation) RequireLive() error {
	if !a.MarketIsLive {
		return ErrMarketInactive
	}
	return nil
}

// LoadActivation reads only the explicit activation control, without provider or signing configuration.
func LoadActivation() (Activation, error) {
	switch os.Getenv("MARKET_IS_LIVE") {
	case "", "false":
		return Activation{}, nil
	case "true":
		return Activation{MarketIsLive: true}, nil
	default:
		return Activation{}, errors.New("MARKET_IS_LIVE must be true or false")
	}
}

// Kept private for the full configuration loader.
func loadActivation() (Activation, error) { return LoadActivation() }
