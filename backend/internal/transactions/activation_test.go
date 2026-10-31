package transactions

import (
	"context"
	"errors"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func TestInactiveServiceAllowsValidationButDeniesSignedTransactionsAndRegistry(t *testing.T) {
	f := newFixture(t)
	f.service.Activation = config.Activation{}
	if _, err := f.service.Validate(context.Background(), f.request); err != nil {
		t.Fatalf("passive validation failed: %v", err)
	}
	f.sign(t, f.key)
	for attempt := 0; attempt < 2; attempt++ {
		if hash, err := f.service.Submit(context.Background(), f.request); hash != "" || !errors.Is(err, config.ErrMarketInactive) {
			t.Fatalf("attempt %d: hash=%s error=%v", attempt, hash, err)
		}
	}
	for _, action := range []string{"initialize", "publish", "update", "transfer", "claim"} {
		_, err := f.service.SubmitRegistry(context.Background(), RegistryRequest{Operation: RegistryOperation{Action: action}})
		if !errors.Is(err, config.ErrMarketInactive) {
			t.Fatalf("registry %s: %v", action, err)
		}
	}
	if f.provider.submissions != 0 {
		t.Fatal("inactive service submitted")
	}
	// Direct authorization must also stop before signer/DB access.
	if _, err := f.service.authorizeBody(context.Background(), f.request, nil, "", nil, provider.Protocol{}, nil); !errors.Is(err, config.ErrMarketInactive) {
		t.Fatal(err)
	}
}

func TestInactiveServiceCannotRetryDurableAuthorization(t *testing.T) {
	f, signer := boundaryAuthorizedFixture(t)
	if _, err := f.service.Submit(context.Background(), f.request); err != nil {
		t.Fatal(err)
	}
	calls, submissions := signer.calls, f.provider.submissions
	f.service.Activation = config.Activation{}
	if _, err := f.service.Submit(context.Background(), f.request); !errors.Is(err, config.ErrMarketInactive) {
		t.Fatal(err)
	}
	if signer.calls != calls || f.provider.submissions != submissions {
		t.Fatal("inactive retry signed or resubmitted durable bytes")
	}
}

type inactiveSubmissionProvider struct{ *privateProvider }

func (p inactiveSubmissionProvider) Submit(context.Context, string) (string, error) {
	return "", config.ErrMarketInactive
}

func TestInactiveProviderDenialIsNotAnAmbiguousSubmission(t *testing.T) {
	f := newFixture(t)
	f.sign(t, f.key)
	f.service.Provider = inactiveSubmissionProvider{f.provider}
	hash, err := f.service.Submit(context.Background(), f.request)
	var pending *PendingSubmissionError
	if hash != "" || !errors.Is(err, config.ErrMarketInactive) || errors.As(err, &pending) {
		t.Fatalf("known denied submission became pending: %s %v", hash, err)
	}
}
