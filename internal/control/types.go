// Package control defines the public session protocol without exposing runtime configuration.
package control

import (
	"strings"
	"time"
)

type Identity struct {
	WorkspaceID     string   `json:"workspace_id"`
	SessionID       string   `json:"session_id"`
	ProtocolVersion int      `json:"protocol_version"`
	Capabilities    []string `json:"capabilities"`
}

type Snapshot struct {
	Identity          Identity     `json:"identity"`
	Revision          uint64       `json:"revision"`
	ObservedAt        time.Time    `json:"observed_at"`
	Nodes             []Node       `json:"nodes"`
	Processes         []Process    `json:"processes"`
	Containers        []Container  `json:"containers"`
	Diagnostics       []Diagnostic `json:"diagnostics"`
	ComposeConfigured bool         `json:"compose_configured,omitempty"`
}

type Node struct {
	Version                int      `json:"version,omitempty"`
	AllActions             *bool    `json:"all_actions,omitempty"`
	ObservedState          string   `json:"observed_state,omitempty"`
	ObservedReason         string   `json:"observed_reason,omitempty"`
	ReadinessChecked       bool     `json:"readiness_checked,omitempty"`
	DependsOn              []string `json:"depends_on"`
	ID                     string   `json:"id"`
	ProjectID              string   `json:"project_id"`
	Name                   string   `json:"name"`
	Kind                   string   `json:"kind"`
	State                  string   `json:"state"`
	Reason                 string   `json:"reason"`
	Ownership              string   `json:"ownership"`
	AllowedActions         []string `json:"allowed_actions"`
	ResourceRefs           []string `json:"resource_refs"`
	DependencyResourceRefs []string `json:"dependency_resource_refs,omitempty"`
	Metric                 Metric   `json:"metric"`
	MetricSource           string   `json:"metric_source,omitempty"`
	MetricError            string   `json:"metric_error,omitempty"`
	Ports                  []Port   `json:"ports"`
}

type Metric struct {
	SampledAt    *time.Time `json:"sampled_at"`
	Known        bool       `json:"known"`
	Partial      bool       `json:"partial"`
	RSSBytes     *uint64    `json:"rss_bytes"`
	CPUPercent   *float64   `json:"cpu_percent"`
	UptimeMillis *int64     `json:"uptime_millis"`
}

type Process struct {
	ID                string `json:"id"`
	PID               int32  `json:"pid"`
	CreatedUnixMillis *int64 `json:"created_unix_millis"`
	Ownership         string `json:"ownership"`
	Metric            Metric `json:"metric"`
}

type Container struct {
	LegacyDependency   bool                `json:"legacy_dependency,omitempty"`
	EndpointIdentity   string              `json:"endpoint_identity"`
	ID                 string              `json:"id"`
	ResourceRef        string              `json:"resource_ref"`
	ServiceID          string              `json:"service_id"`
	Name               string              `json:"name"`
	Image              string              `json:"image"`
	State              string              `json:"state"`
	Health             string              `json:"health"`
	Reason             string              `json:"reason"`
	PublishedEndpoints []PublishedEndpoint `json:"published_endpoints"`
	Metric             Metric              `json:"metric"`
	MetricError        string              `json:"metric_error,omitempty"`
}

type PublishedEndpoint struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type Port struct {
	Port         int      `json:"port"`
	Status       string   `json:"status"`
	Reason       string   `json:"reason"`
	ResourceRefs []string `json:"resource_refs"`
}

type Diagnostic struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	File     string `json:"file,omitempty"`
	Field    string `json:"field,omitempty"`
	Message  string `json:"message"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
}

type PlanRequest struct {
	Action  string   `json:"action"`
	Targets []string `json:"targets"`
	Port    int      `json:"port,omitempty"`
}

type Plan struct {
	ID          string     `json:"id"`
	SessionID   string     `json:"session_id"`
	Action      string     `json:"action"`
	Targets     []string   `json:"targets"`
	Affected    []string   `json:"affected"`
	Stop        *StopScope `json:"stop_scope,omitempty"`
	ExpiresAt   time.Time  `json:"expires_at"`
	Fingerprint string     `json:"fingerprint"`
	Warnings    []string   `json:"warnings"`
}

// StopScope identifies the disruptive part of a plan. Affected can also include
// unchanged prerequisites. A nil scope denotes a host without this evidence.
type StopScope struct {
	Nodes      []string `json:"nodes"`
	Containers []string `json:"containers"`
}

type SubmitRequest struct {
	PlanID         string `json:"plan_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

type Operation struct {
	ID        string         `json:"id"`
	SessionID string         `json:"session_id"`
	Action    string         `json:"action"`
	State     string         `json:"state"`
	Results   []TargetResult `json:"results"`
	Error     *APIError      `json:"error,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type TargetResult struct {
	Target string    `json:"target"`
	State  string    `json:"state"`
	Error  *APIError `json:"error,omitempty"`
}

type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *APIError) Error() string { return e.Message }

// StaleConfiguration reports a frozen workspace input that has changed.
func StaleConfiguration(root string) *APIError {
	quotedRoot := "'" + strings.ReplaceAll(root, "'", "'\"'\"'") + "'"
	return &APIError{
		Code: "plan_conflict",
		Message: "A configuration input differs from the active StackHarbor workspace session. " +
			"Opening a new terminal can reconnect to that same session. " +
			"After closing the workspace session, rerun your original command. " +
			"Review and close this workspace with: stackharbor kill --root " + quotedRoot,
	}
}
