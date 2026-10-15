package api

import (
	"errors"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/transactions"
)

func TestPendingSubmissionResponseDoesNotReportRejectionOrDifferentHash(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	result, err := submissionResponse("", &transactions.PendingSubmissionError{Hash: hash})
	if err != nil {
		t.Fatal(err)
	}
	value := result.(store.Document)
	if value["txHash"] != hash || value["pending"] != true {
		t.Fatalf("unsafe pending response: %#v", value)
	}
	if _, err = submissionResponse("", errors.New("transaction unavailable")); err == nil {
		t.Fatal("validation failure reported submission")
	}
	result, err = submissionResponse(hash, nil)
	if err != nil || result.(store.Document)["pending"] != nil {
		t.Fatal("confirmed provider acceptance marked unknown")
	}
}
