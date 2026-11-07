package admin

import (
	"encoding/json"
	"time"
)

// Observation describes freshness independently of the last successful payload.
type Observation struct {
	Source          string          `json:"source"`
	Status          string          `json:"status"`
	SampledAt       time.Time       `json:"sampledAt"`
	LastSuccessAt   *time.Time      `json:"lastSuccessAt"`
	IntervalSeconds int             `json:"intervalSeconds"`
	Reason          string          `json:"reason"`
	Data            json.RawMessage `json:"data"`
}
type HistoryPoint struct {
	SampledAt time.Time       `json:"sampledAt"`
	Section   string          `json:"section"`
	Data      json.RawMessage `json:"data"`
}
type HistoryResponse struct {
	Range  string         `json:"range"`
	Entity string         `json:"entity"`
	Points []HistoryPoint `json:"points"`
}
type DetailPage struct {
	SampledAt  *time.Time       `json:"sampledAt,omitempty"`
	Status     string           `json:"status,omitempty"`
	Truncated  bool             `json:"truncated,omitempty"`
	Items      []map[string]any `json:"items"`
	NextCursor *string          `json:"nextCursor"`
}
