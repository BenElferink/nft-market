package provider

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"
)

// connectionDiagnostic reports only fixed categories and local timings. Never
// include an upstream error, URL, header, response body or credential in logs.
// It is owned by Connect's goroutine; admission expiry does not access it.
type connectionDiagnostic struct {
	started, dialStarted time.Time
	dialDuration         time.Duration
	phase                string
	class                AdmissionClass
	token                int64
	remaining            time.Duration
	bounded, upgraded    bool
	status               int
	cause                error
}

func connectionFailureCategory(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, ErrAdmissionLeaseLost):
		return "lease_lost"
	case isAdmissionFailure(err):
		return "admission"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns"
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return "timeout"
	}
	return "transport_or_protocol"
}

func (d connectionDiagnostic) report(err error) {
	if err == nil || d.dialStarted.IsZero() {
		return
	}
	if d.cause != nil {
		err = d.cause
	}
	attrs := []any{
		"provider", "ogmios", "phase", d.phase,
		"category", connectionFailureCategory(err), "work_class", int(d.class),
		"lease_token", d.token, "upgraded", d.upgraded, "http_status", d.status,
		"before_dial_ms", d.dialStarted.Sub(d.started).Milliseconds(),
		"dial_ms", d.dialDuration.Milliseconds(), "total_ms", time.Since(d.started).Milliseconds(),
	}
	if d.bounded {
		attrs = append(attrs, "remaining_at_dial_ms", d.remaining.Milliseconds())
	}
	slog.Warn("provider connection failed", attrs...)
}
