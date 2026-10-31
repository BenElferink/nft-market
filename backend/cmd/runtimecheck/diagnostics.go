package main

import (
	"context"
	"errors"
	"net"

	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// Diagnostic fields are internal constants, never error text or response values.
// Discard the original cause after classification: even SDK wrapper formatting
// must not retain a token, session, credential or provider message for output.
type diagnosticStage string
type diagnosticCause string

const (
	stageExchange  diagnosticStage = "exchange"
	stageIdentity  diagnosticStage = "caller_identity"
	stageArguments diagnosticStage = "arguments"
	stageConfig    diagnosticStage = "configuration"
	stageObject    diagnosticStage = "object"
	stageOutput    diagnosticStage = "output"
	stageRotation  diagnosticStage = "rotation"
)

type diagnosticFailure struct {
	stage diagnosticStage
	cause diagnosticCause
}

func (e *diagnosticFailure) Error() string {
	return "runtimecheck_" + string(e.stage) + "_" + string(e.cause)
}
func diagnostic(stage diagnosticStage, cause diagnosticCause) error {
	return &diagnosticFailure{stage: stage, cause: cause}
}

// Existing exchange diagnostics survive credentials-cache and SDK operation
// wrappers instead of being collapsed into a GetCallerIdentity failure.
func classifyFailure(stage diagnosticStage, err error) error {
	var known *diagnosticFailure
	if errors.As(err, &known) {
		return known
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return diagnostic(stage, "timeout")
	}
	if errors.Is(err, context.Canceled) {
		return diagnostic(stage, "canceled")
	}
	var api smithy.APIError
	if errors.As(err, &api) {
		// The API code is untrusted. Only these exact values select fixed labels;
		// no code, message or request ID from the response is interpolated.
		switch api.ErrorCode() {
		case "AccessDenied", "AccessDeniedException":
			return diagnostic(stage, "api_access_denied")
		case "InvalidIdentityToken":
			return diagnostic(stage, "api_invalid_identity_token")
		case "ExpiredToken", "ExpiredTokenException":
			return diagnostic(stage, "api_expired_token")
		case "IDPCommunicationError":
			return diagnostic(stage, "api_idp_communication_error")
		case "IDPRejectedClaim":
			return diagnostic(stage, "api_idp_rejected_claim")
		case "RegionDisabledException", "RegionDisabled":
			return diagnostic(stage, "api_region_disabled")
		case "MalformedPolicyDocument":
			return diagnostic(stage, "api_malformed_policy")
		case "PackedPolicyTooLarge":
			return diagnostic(stage, "api_policy_too_large")
		case "InvalidClientTokenId":
			return diagnostic(stage, "api_invalid_client_token")
		case "SignatureDoesNotMatch", "InvalidSignatureException":
			return diagnostic(stage, "api_invalid_signature")
		case "RequestExpired":
			return diagnostic(stage, "api_request_expired")
		case "Throttling", "ThrottlingException", "TooManyRequestsException", "RequestLimitExceeded":
			return diagnostic(stage, "api_throttled")
		case "InternalFailure", "InternalError", "ServiceUnavailable":
			return diagnostic(stage, "api_service_unavailable")
		case "ValidationError":
			return diagnostic(stage, "api_validation_error")
		default:
			return diagnostic(stage, "api_other")
		}
	}
	var transport net.Error
	if errors.As(err, &transport) {
		if transport.Timeout() {
			return diagnostic(stage, "timeout")
		}
		return diagnostic(stage, "network")
	}
	var response *smithyhttp.ResponseError
	if errors.As(err, &response) && response.Response != nil && response.Response.Response != nil {
		switch response.HTTPStatusCode() {
		case 401:
			return diagnostic(stage, "http_unauthorized")
		case 403:
			return diagnostic(stage, "http_forbidden")
		case 429:
			return diagnostic(stage, "http_throttled")
		default:
			if response.HTTPStatusCode() >= 500 && response.HTTPStatusCode() <= 599 {
				return diagnostic(stage, "http_server_error")
			}
			return diagnostic(stage, "http_other")
		}
	}
	return diagnostic(stage, "failed")
}

func safeFailureMessage(err error) string {
	var known *diagnosticFailure
	if errors.As(err, &known) {
		return known.Error()
	}
	return "runtimecheck_failed"
}
