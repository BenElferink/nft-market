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
type Container struct {
	Name               string     `json:"name"`
	Image              string     `json:"image"`
	Ready              bool       `json:"ready"`
	Restarts           int        `json:"restarts"`
	Reason             string     `json:"reason"`
	CPUCores           *float64   `json:"cpuCores"`
	MemoryBytes        *float64   `json:"memoryBytes"`
	CPURequestCores    *float64   `json:"cpuRequestCores"`
	CPULimitCores      *float64   `json:"cpuLimitCores"`
	MemoryRequestBytes *float64   `json:"memoryRequestBytes"`
	MemoryLimitBytes   *float64   `json:"memoryLimitBytes"`
	SampledAt          *time.Time `json:"sampledAt"`
	Window             string     `json:"window"`
}
type Pod struct {
	NodeName   string      `json:"nodeName"`
	Name       string      `json:"name"`
	Namespace  string      `json:"namespace"`
	OwnerKind  string      `json:"ownerKind"`
	OwnerName  string      `json:"ownerName"`
	Phase      string      `json:"phase"`
	Ready      bool        `json:"ready"`
	Restarts   int         `json:"restarts"`
	Reason     string      `json:"reason"`
	Containers []Container `json:"containers"`
}
type Workload struct {
	UID                string   `json:"uid"`
	DesiredReplicas    *int32   `json:"desiredReplicas"`
	ObservedReplicas   *int32   `json:"observedReplicas"`
	ReadyReplicas      *int32   `json:"readyReplicas"`
	UpdatedReplicas    *int32   `json:"updatedReplicas"`
	Generation         *int64   `json:"generation"`
	ObservedGeneration *int64   `json:"observedGeneration"`
	GenerationCurrent  *bool    `json:"generationCurrent"`
	Namespace          string   `json:"namespace"`
	CPURequestCores    *float64 `json:"cpuRequestCores"`
	CPULimitCores      *float64 `json:"cpuLimitCores"`
	MemoryRequestBytes *float64 `json:"memoryRequestBytes"`
	MemoryLimitBytes   *float64 `json:"memoryLimitBytes"`
	Kind               string   `json:"kind"`
	Name               string   `json:"name"`
	Pods               int      `json:"pods"`
	Ready              int      `json:"ready"`
	CPUCores           *float64 `json:"cpuCores"`
	MemoryBytes        *float64 `json:"memoryBytes"`
}
type PVC struct {
	Namespace      string   `json:"namespace"`
	Name           string   `json:"name"`
	Phase          string   `json:"phase"`
	StorageClass   string   `json:"storageClass"`
	CapacityBytes  *float64 `json:"capacityBytes"`
	RequestedBytes *float64 `json:"requestedBytes"`
}
type Event struct {
	Namespace     string     `json:"namespace"`
	Type          string     `json:"type"`
	Reason        string     `json:"reason"`
	Kind          string     `json:"kind"`
	Name          string     `json:"name"`
	Count         int        `json:"count"`
	LastTimestamp *time.Time `json:"lastTimestamp"`
}

// PoolerOwner contains configuration only. Generated workload readiness and
// resource totals are not inferred from a Pooler name or copied into this row.
type PoolerOwner struct {
	Namespace        string `json:"namespace"`
	Name             string `json:"name"`
	UID              string `json:"uid"`
	Cluster          string `json:"cluster"`
	Generation       *int64 `json:"generation"`
	DesiredInstances *int32 `json:"desiredInstances"`
}
type KubernetesData struct {
	Poolers       []PoolerOwner    `json:"poolers"`
	PoolersStatus string           `json:"poolersStatus,omitempty"`
	Workloads     []Workload       `json:"workloads"`
	Pods          []Pod            `json:"pods"`
	Nodes         []map[string]any `json:"nodes"`
	NodesStatus   string           `json:"nodesStatus"`
	PVCs          []PVC            `json:"pvcs"`
	Events        []Event          `json:"events"`
	EventsOmitted int              `json:"eventsOmitted"`
}
type Backup struct {
	Namespace       string     `json:"namespace"`
	Schedule        string     `json:"schedule"`
	LastScheduledAt *time.Time `json:"lastScheduledAt"`
	Kind            string     `json:"kind"`
	Name            string     `json:"name"`
	Cluster         string     `json:"cluster"`
	Phase           string     `json:"phase"`
	StartedAt       *time.Time `json:"startedAt"`
	StoppedAt       *time.Time `json:"stoppedAt"`
}
type Metric struct {
	Name      string    `json:"name"`
	Pod       string    `json:"pod"`
	Value     float64   `json:"value"`
	SampledAt time.Time `json:"sampledAt"`
}
