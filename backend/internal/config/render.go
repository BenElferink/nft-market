package config

import (
	"errors"
	"os"
	"strings"
)

const (
	BrokerActive   = "active"
	BrokerStandby  = "standby"
	BrokerRequests = "requests"
)

func (c *Config) loadBrokerMode(command string) error {
	c.BrokerMode = os.Getenv("BROKER_MODE")
	if c.BrokerMode == "" {
		c.BrokerMode = BrokerActive
		return nil
	}
	if command != "broker" || os.Getenv("RUNTIME_PLATFORM") != RuntimeRender || os.Getenv("DATABASE_CONNECTION_MODE") != DatabaseRenderTLS {
		return errors.New("BROKER_MODE belongs only to the explicit Render broker workload")
	}
	return c.validateBrokerMode(command)
}

func (c Config) validateBrokerMode(command string) error {
	if os.Getenv("BROKER_MODE") != "" && command != "broker" {
		return errors.New("BROKER_MODE belongs only to the Render broker workload")
	}
	switch c.BrokerMode {
	case "", BrokerActive:
		return nil
	case BrokerStandby, BrokerRequests:
		if command == "broker" && c.HistorySource == "adder" && !c.Activation.MarketIsLive {
			if c.BrokerMode == BrokerRequests && (c.OgmiosURL == "" || c.KupoURL == "") {
				return errors.New("broker requests mode requires configured Ogmios and Kupo endpoints")
			}
			return nil
		}
		return errors.New("broker standby/requests requires HISTORY_SOURCE=adder and MARKET_IS_LIVE=false")
	default:
		return errors.New("BROKER_MODE must be standby, requests or active")
	}
}

// The immutable image has several roles, but its credentials are never shared.
// Refuse a mistakenly inherited provider or management environment at startup.
func (c Config) validateRenderWorkload(command string) error {
	if err := c.validateBrokerMode(command); err != nil {
		return err
	}
	switch command {
	case "api", "broker", "fee-authorizer", "baseline", "backup", "operator":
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
	if command != "api" && strings.TrimSpace(os.Getenv("NFTCDN_KEY")) != "" {
		return errors.New("image CDN key belongs only to the public API")
	}
	if command == "api" || command == "broker" || command == "fee-authorizer" {
		if os.Getenv("PORT") == "" {
			return errors.New("Render HTTP workload requires PORT")
		}
	}
	return nil
}
