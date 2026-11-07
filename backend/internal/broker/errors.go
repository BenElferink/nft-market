package broker

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"net/http"
	"time"
)

type wireError struct {
	Code       string `json:"code"`
	RetryAfter int    `json:"retryAfter,omitempty"`
	Status     int    `json:"status,omitempty"`
}

var errorCodes = map[string]error{
	"inactive": config.ErrMarketInactive, "admission-unavailable": provider.ErrAdmissionUnavailable,
	"lease-lost": provider.ErrAdmissionLeaseLost, "public-budget": provider.ErrPublicBudget,
	"response-bound": provider.ErrResponseTooLarge, "match-overflow": provider.ErrMatchOverflow,
	"datum-unavailable": provider.ErrDatumUnavailable, "checkpoint-changed": provider.ErrCheckpointChanged,
	"index-behind": provider.ErrIndexBehind, "blockfrost-disabled": provider.ErrBlockfrostDisabled,
	"blockfrost-budget": provider.ErrBlockfrostBudget, "canceled": context.Canceled,
	"deadline": context.DeadlineExceeded, "invalid": errInvalid, "denied": errDenied, "operation": errOperation,
}

func writeError(w http.ResponseWriter, err error) {
	e := wireError{Code: "provider-failed"}
	status := http.StatusBadGateway
	var capacity provider.AdmissionError
	var upstream provider.HTTPError
	if errors.As(err, &capacity) {
		e.Code = "admission"
		e.RetryAfter = capacity.RetryAfterSeconds()
		status = http.StatusTooManyRequests
	} else {
		for code, target := range errorCodes {
			if errors.Is(err, target) {
				e.Code = code
				break
			}
		}
		if e.Code == "provider-failed" && errors.As(err, &upstream) {
			e.Code = "upstream-http"
			e.Status = upstream.Status
		}
	}
	switch e.Code {
	case "invalid":
		status = http.StatusBadRequest
	case "denied", "inactive":
		status = http.StatusForbidden
	case "operation":
		status = http.StatusNotFound
	case "admission-unavailable", "lease-lost", "public-budget":
		status = http.StatusServiceUnavailable
	case "deadline":
		status = http.StatusGatewayTimeout
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e)
}
func decodeError(e wireError) error {
	if e.Code == "admission" && e.RetryAfter >= 1 && e.RetryAfter <= 60 {
		return provider.AdmissionError{RetryAfter: time.Duration(e.RetryAfter) * time.Second}
	}
	if e.Code == "upstream-http" && e.Status >= 100 && e.Status <= 599 {
		return provider.HTTPError{Status: e.Status}
	}
	if err, ok := errorCodes[e.Code]; ok {
		return err
	}
	return errors.New("broker provider operation failed")
}
