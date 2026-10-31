package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/aws-sdk-go-v2/service/sts/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

const secretCanary = "PRIVATE-JWT-CREDENTIAL-SESSION-ARN-CANARY"

func TestFailureClassificationWhitelistAndSanitization(t *testing.T) {
	for _, tc := range []struct{ code, label string }{
		{"AccessDenied", "api_access_denied"}, {"InvalidIdentityToken", "api_invalid_identity_token"},
		{"ExpiredToken", "api_expired_token"}, {"IDPCommunicationError", "api_idp_communication_error"},
		{"IDPRejectedClaim", "api_idp_rejected_claim"}, {"ThrottlingException", "api_throttled"},
		{"InternalFailure", "api_service_unavailable"}, {"InvalidClientTokenId", "api_invalid_client_token"},
		{secretCanary, "api_other"},
	} {
		err := &smithy.OperationError{ServiceID: secretCanary, OperationName: secretCanary, Err: &smithy.GenericAPIError{Code: tc.code, Message: secretCanary}}
		for _, stage := range []diagnosticStage{stageExchange, stageIdentity} {
			got := classifyFailure(stage, err)
			want := "runtimecheck_" + string(stage) + "_" + tc.label
			if got.Error() != want || safeFailureMessage(got) != want || strings.Contains(got.Error(), secretCanary) {
				t.Fatal("unsafe or incorrect diagnostic", got)
			}
			var original smithy.APIError
			if errors.As(got, &original) {
				t.Fatal("diagnostic retained original API error")
			}
		}
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "timeout"}, {context.Canceled, "canceled"},
		{&url.Error{Op: secretCanary, URL: secretCanary, Err: &net.DNSError{Err: secretCanary, IsTimeout: true}}, "timeout"},
		{&url.Error{Op: secretCanary, URL: secretCanary, Err: &net.DNSError{Err: secretCanary}}, "network"},
		{&smithyhttp.ResponseError{Response: &smithyhttp.Response{Response: &http.Response{StatusCode: 403}}, Err: errors.New(secretCanary)}, "http_forbidden"},
		{&smithyhttp.ResponseError{Response: &smithyhttp.Response{Response: &http.Response{StatusCode: 503}}, Err: errors.New(secretCanary)}, "http_server_error"},
		{errors.New(secretCanary), "failed"},
	} {
		got := classifyFailure(stageIdentity, tc.err)
		if got.Error() != "runtimecheck_caller_identity_"+tc.want {
			t.Fatal("incorrect failure category", got)
		}
	}
	if safeFailureMessage(errors.New(secretCanary)) != "runtimecheck_failed" {
		t.Fatal("unknown top-level error leaked")
	}
}

func TestExchangeDiagnosticSurvivesSDKCredentialWrappers(t *testing.T) {
	for _, tc := range []struct{ stage, apiCode, want string }{
		{"exchange", "AccessDenied", "runtimecheck_exchange_api_access_denied"},
		{"exchange", "InvalidIdentityToken", "runtimecheck_exchange_api_invalid_identity_token"},
		{"exchange", secretCanary, "runtimecheck_exchange_api_other"},
		{"identity", "AccessDenied", "runtimecheck_caller_identity_api_access_denied"},
	} {
		t.Run(tc.stage+tc.apiCode, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(file, []byte(secretCanary), 0600); err != nil {
				t.Fatal(err)
			}
			calls := map[string]int{}
			transport := fakeHTTP(func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				stage := "identity"
				if r.Form.Get("Action") == "AssumeRoleWithWebIdentity" {
					stage = "exchange"
				}
				calls[stage]++
				status := 403
				body := `<ErrorResponse><Error><Code>` + tc.apiCode + `</Code><Message>` + secretCanary + `</Message></Error><RequestId>` + secretCanary + `</RequestId></ErrorResponse>`
				if stage == "exchange" && tc.stage == "identity" {
					status = 200
					body = `<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Provider>https://oidc.render.com/` + testWorkspace + `</Provider><Audience>sts.amazonaws.com</Audience><SubjectFromWebIdentityToken>workspace:` + testWorkspace + `:environment:` + testEnvironment + `:service:` + testService + `</SubjectFromWebIdentityToken><Credentials><AccessKeyId>synthetic</AccessKeyId><SecretAccessKey>synthetic</SecretAccessKey><SessionToken>synthetic</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"text/xml"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			o := parsed(t, "identity")
			cfg, _ := oneAttemptConfig(aws.Config{Region: "us-east-2", HTTPClient: transport}, o, file)
			_, err := check(context.Background(), o, sts.NewFromConfig(cfg), nil)
			if err == nil || safeFailureMessage(err) != tc.want || calls["exchange"] != 1 || calls[tc.stage] != 1 {
				t.Fatal("lost classification or retried", safeFailureMessage(err), calls)
			}
		})
	}
}

func TestClaimAndCredentialDiagnosticsRemainSpecific(t *testing.T) {
	for _, cause := range []string{"issuer", "audience", "subject", "credentials"} {
		t.Run(cause, func(t *testing.T) {
			o := parsed(t, "identity")
			v := verifiedExchange{expected: o, client: exchangeFunc(func(context.Context, *sts.AssumeRoleWithWebIdentityInput) (*sts.AssumeRoleWithWebIdentityOutput, error) {
				out := &sts.AssumeRoleWithWebIdentityOutput{Provider: aws.String("https://oidc.render.com/" + testWorkspace), Audience: aws.String("sts.amazonaws.com"), SubjectFromWebIdentityToken: aws.String("workspace:" + testWorkspace + ":environment:" + testEnvironment + ":service:" + testService), Credentials: &types.Credentials{AccessKeyId: aws.String(secretCanary), SecretAccessKey: aws.String(secretCanary), SessionToken: aws.String(secretCanary), Expiration: aws.Time(time.Now().Add(time.Hour))}}
				switch cause {
				case "issuer":
					out.Provider = aws.String(secretCanary)
				case "audience":
					out.Audience = aws.String(secretCanary)
				case "subject":
					out.SubjectFromWebIdentityToken = aws.String(secretCanary)
				case "credentials":
					out.Credentials.Expiration = nil
				}
				return out, nil
			})}
			_, err := v.AssumeRoleWithWebIdentity(context.Background(), &sts.AssumeRoleWithWebIdentityInput{RoleArn: aws.String(testRole)})
			want := "runtimecheck_exchange_" + cause + "_mismatch"
			if cause == "credentials" {
				want = "runtimecheck_exchange_credentials_malformed_or_expired"
			}
			wrapped := fmt.Errorf("SDK wrapper %s: %w", secretCanary, err)
			if got := classifyFailure(stageIdentity, wrapped); got.Error() != want || safeFailureMessage(wrapped) != want {
				t.Fatal("claim diagnostic lost or leaked", got)
			}
		})
	}
}

func TestTokenFileDiagnosticNeverIncludesPath(t *testing.T) {
	file := filepath.Join(t.TempDir(), secretCanary)
	_, err := diagnosticTokenFile(file).GetIdentityToken()
	if err == nil || err.Error() != "runtimecheck_exchange_token_file_missing" {
		t.Fatal("missing token diagnostic", err)
	}
	o := parsed(t, "identity")
	cfg, _ := oneAttemptConfig(aws.Config{Region: "us-east-2", HTTPClient: fakeHTTP(func(*http.Request) (*http.Response, error) {
		t.Fatal("missing token made HTTP request")
		return nil, nil
	})}, o, file)
	_, err = check(context.Background(), o, sts.NewFromConfig(cfg), nil)
	if safeFailureMessage(err) != "runtimecheck_exchange_token_file_missing" {
		t.Fatal("token diagnostic lost", safeFailureMessage(err))
	}
}
