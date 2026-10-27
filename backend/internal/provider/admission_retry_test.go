package provider

import (
	"errors"
	"testing"
	"time"
)

func TestAdmissionRetryDelayOnlyDefersTypedDependencyFailures(t *testing.T) {
	for _, tc := range []struct {
		err   error
		delay time.Duration
		ok    bool
	}{
		{AdmissionError{RetryAfter: time.Second}, time.Second, true},
		{AdmissionError{RetryAfter: 0}, time.Second, true},
		{AdmissionError{RetryAfter: time.Hour}, 5 * time.Minute, true},
		{errors.Join(errors.New("wrapper"), ErrAdmissionUnavailable), 30 * time.Second, true},
		{ErrAdmissionLeaseLost, 30 * time.Second, true},
		{errors.New("provider temporarily unavailable"), 0, false},
		{errors.New("invalid deterministic payload"), 0, false},
		{nil, 0, false},
	} {
		delay, ok := AdmissionRetryDelay(tc.err)
		if delay != tc.delay || ok != tc.ok {
			t.Fatalf("typed retry delay for %v: %s %v", tc.err, delay, ok)
		}
	}
}
