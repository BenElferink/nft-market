package cardano

type CNFTCloseState struct {
	Timeout       string           `json:"timeout,omitempty"`
	EmergencyKey  string           `json:"emergencyKey,omitempty"`
	RequiredValue MarketOrderValue `json:"requiredValue"`
}
