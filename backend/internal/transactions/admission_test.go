package transactions

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"testing"
	"time"
)

func TestAdmissionBeforeDispatchPreservesIntentAndDoesNotBecomePending(t *testing.T) {
	f := newFixture(t)
	f.sign(t, f.key)
	body, hash, witnesses := f.request.CBOR, f.request.BodyHash, f.request.Witnesses
	f.provider.submitError = provider.AdmissionError{RetryAfter: 3 * time.Second}
	_, err := f.service.Submit(context.Background(), f.request)
	var capacity provider.AdmissionError
	var pending *PendingSubmissionError
	if !errors.As(err, &capacity) || errors.As(err, &pending) || f.provider.submissions != 1 {
		t.Fatalf("known undispatched work was replayed or made ambiguous: %v calls=%d", err, f.provider.submissions)
	}
	if f.request.CBOR != body || f.request.BodyHash != hash || f.request.Witnesses != witnesses {
		t.Fatal("admission changed reviewed body or wallet intent")
	}
}
func TestAdmissionInfrastructureFailureAfterPossibleWriteRemainsPending(t *testing.T) {
	for _, failure := range []error{provider.ErrAdmissionUnavailable, provider.ErrAdmissionLeaseLost, context.DeadlineExceeded, errors.New("response lost after write")} {
		f := newFixture(t)
		f.sign(t, f.key)
		f.provider.submitError = failure
		_, err := f.service.Submit(context.Background(), f.request)
		var pending *PendingSubmissionError
		if !errors.As(err, &pending) || pending.Hash != f.request.BodyHash || f.provider.submissions != 1 {
			t.Fatalf("ambiguous dispatch lost body hash: %v calls=%d", err, f.provider.submissions)
		}
	}
}
