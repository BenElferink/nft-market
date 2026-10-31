package admin

import (
	"encoding/json"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

// No Render management API or Google credential discovery is part of a console
// read. SQL can describe workloads but cannot certify native backups or PITR.
func applyRenderRuntimeSources(sources map[string]RuntimeSource, activation config.Activation) {
	for key, reason := range map[string]string{
		"renderPlatform": "Native Render service configuration has not been observed by this SQL-only console",
		"renderRecovery": "Native PITR and independent backup recovery are not proven by SQL observations",
	} {
		sources[key] = runtimeSource("render-native", reason)
	}
	raw, _ := json.Marshal(map[string]any{
		"consoleMarketIsLive":         activation.MarketIsLive,
		"operatorActivationAvailable": false,
		"apiMarketIsLive":             nil,
		"brokerMarketIsLive":          nil,
		"authorizerMarketIsLive":      nil,
	})
	sources["activation"] = RuntimeSource{Source: "console-process-configuration", Status: "partial", Reason: "This console cannot activate trading; other services enforce activation independently and their current settings have not been observed", CheckedAt: time.Now().UTC(), Data: raw}
}
