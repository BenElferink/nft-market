package config

import (
	"errors"
	"os"
)

// The immutable image has several roles, but its credentials are never shared.
// Refuse a mistakenly inherited provider or management environment at startup.
func (c Config) validateRenderWorkload(command string) error {
	switch command {
	case "api", "broker", "fee-authorizer", "admin", "baseline", "backup", "operator", "console-password-hash":
	default:
		return errors.New("unsupported Render workload")
	}
	for _, key := range []string{"GOOGLE_APPLICATION_CREDENTIALS", "CLOUD_SQL_INSTANCE_CONNECTION_NAME", "DATABASE_ROLE_BUDGET_JSON", "K_SERVICE", "RENDER_API_KEY", "RENDER_API_TOKEN", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "FEE_AUTHORIZER_KMS_KEY_VERSION"} {
		if os.Getenv(key) != "" {
			return errors.New("Render workload contains a forbidden static, Google or management credential setting")
		}
	}
	if command != "broker" {
		for _, key := range []string{"OGMIOS_URL", "OGMIOS_API_KEY", "KUPO_URL", "KUPO_API_KEY", "BLOCKFROST_PROJECT_ID", "UTXORPC_URL", "UTXORPC_API_KEY", "KOIOS_URL"} {
			if os.Getenv(key) != "" {
				return errors.New("provider configuration belongs only to the private broker")
			}
		}
	}
	if command == "broker" && c.HistorySource != "adder" {
		return errors.New("Render broker requires HISTORY_SOURCE=adder; qualify its native endpoint before startup")
	}
	if command != "fee-authorizer" && (os.Getenv("AWS_KMS_KEY_ARN") != "" || os.Getenv("FEE_AUTHORIZER_KMS_KEY_VERSION") != "") {
		return errors.New("signing key configuration belongs only to the private authorizer")
	}
	if command == "api" || command == "broker" || command == "fee-authorizer" || command == "admin" {
		if os.Getenv("PORT") == "" {
			return errors.New("Render HTTP workload requires PORT")
		}
	}
	return nil
}
