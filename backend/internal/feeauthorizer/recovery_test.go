package feeauthorizer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestPrivateClientFailuresNeverReturnAuthorityOrReplay(t *testing.T) {
	for _, mode := range []string{"caller-denied", "authorizer-unavailable", "invalid-response", "oversized-response", "cancelled", "oversized-request"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			s := &Server{}
			client, _ := privateTLSClient(t, s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/transactions/submit" {
					t.Error("unexpected private operation")
				}
				switch mode {
				case "caller-denied":
					w.WriteHeader(http.StatusForbidden)
					io.WriteString(w, `{"error":"Private caller is not authorized."}`)
				case "authorizer-unavailable":
					w.WriteHeader(http.StatusServiceUnavailable)
					io.WriteString(w, `{"error":"Fee authorization unavailable."}`)
				case "oversized-response":
					io.WriteString(w, `{"data":"`+strings.Repeat("x", 500001)+`"}`)
				default:
					io.WriteString(w, "invalid JSON")
				}
			}))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancelled" {
				cancel()
			}
			hash := "unchanged-reviewed-hash"
			if mode == "oversized-request" {
				hash = strings.Repeat("x", 360001)
			}
			out, err := client.Call(ctx, "/transactions/submit", map[string]string{"bodyHash": hash})
			if err == nil || out != nil {
				t.Fatal("private failure returned authority", err)
			}
			expected := int32(1)
			if mode == "cancelled" || mode == "oversized-request" {
				expected = 0
			}
			if calls.Load() != expected {
				t.Fatal("failed call reached operation or replayed", calls.Load())
			}
			if mode == "caller-denied" || mode == "authorizer-unavailable" {
				var remote *RemoteError
				if !errors.As(err, &remote) || (mode == "caller-denied" && remote.Status != 403) || (mode == "authorizer-unavailable" && remote.Status != 503) {
					t.Fatal("private status lost", err)
				}
			}
		})
	}
}

func TestAWSKMSDenialAndOutageNeverReturnWitness(t *testing.T) {
	for _, failure := range []string{"access denied", "throttled", "unavailable"} {
		t.Run(failure, func(t *testing.T) {
			fake := newFakeAWSKMS(t)
			fake.signChange = func(*kms.SignInput, *kms.SignOutput) (*kms.SignOutput, error) {
				return nil, errors.New("synthetic private " + failure)
			}
			signer, err := NewAWSKMSSigner(context.Background(), fake, syntheticAWSKeyARN, fake.hash(), config.Activation{MarketIsLive: true})
			if err != nil {
				t.Fatal(err)
			}
			public, witness, err := signer.Sign(context.Background(), bytes.Repeat([]byte{42}, 32))
			if err == nil || public != nil || witness != nil || fake.signCalls != 1 || strings.Contains(err.Error(), "synthetic private") {
				t.Fatal("KMS failure returned authority, leaked details or repeated adapter call", err, fake.signCalls)
			}
		})
	}
}
