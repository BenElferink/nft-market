package cardano

// NativePrice describes raw ledger quantities. It is never converted to an ADA
// price or used for ADA floor/volume calculations. A wildcard requires an
// explicit token choice under PolicyID before transaction preparation.
type NativePrice struct {
	PolicyID string `json:"policyId"`
	Name     string `json:"assetName"`
	Quantity string `json:"quantity"`
	AnyToken bool   `json:"anyToken"`
}
