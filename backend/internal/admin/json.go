package admin

import (
	"encoding/json"
	"time"
)

func observedTime(o Observation) *time.Time {
	if o.SampledAt.IsZero() || o.LastSuccessAt == nil {
		return nil
	}
	at := o.SampledAt
	return &at
}
func (o Observation) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Source          string          `json:"source"`
		Status          string          `json:"status"`
		SampledAt       *time.Time      `json:"sampledAt"`
		LastSuccessAt   *time.Time      `json:"lastSuccessAt"`
		IntervalSeconds int             `json:"intervalSeconds"`
		Reason          string          `json:"reason"`
		Data            json.RawMessage `json:"data"`
	}{o.Source, o.Status, observedTime(o), o.LastSuccessAt, o.IntervalSeconds, o.Reason, o.Data})
}
