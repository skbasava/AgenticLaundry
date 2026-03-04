package domain

import (
	"context"
	"encoding/json"
	"time"
)

// ─── Run status ───────────────────────────────────────────────────────────────

type RunStatus string

const (
	RunPending      RunStatus = "pending"
	RunRunning      RunStatus = "running"
	RunSuspended    RunStatus = "suspended"
	RunCompleted    RunStatus = "completed"
	RunFailed       RunStatus = "failed"
	RunCompensating RunStatus = "compensating"
	RunCompensated  RunStatus = "compensated"
)

type StepStatus string

const (
	StepPending     StepStatus = "pending"
	StepRunning     StepStatus = "running"
	StepCompleted   StepStatus = "completed"
	StepFailed      StepStatus = "failed"
	StepSkipped     StepStatus = "skipped"
	StepCompensated StepStatus = "compensated"
)

// ─── Durable state structs ────────────────────────────────────────────────────

type Run struct {
	ID          string         `json:"id"`
	OrgID       string         `json:"org_id"`
	StoreID     string         `json:"store_id"`
	Workflow    string         `json:"workflow"`
	TriggerType string         `json:"trigger_type"`
	TriggerRef  string         `json:"trigger_ref"`
	Status      RunStatus      `json:"status"`
	CurrentStep int            `json:"current_step"`
	Input       json.RawMessage `json:"input"`
	Context     map[string]any `json:"context"`
	ErrorCode   string         `json:"error_code,omitempty"`
	ErrorMsg    string         `json:"error_message,omitempty"`
	ErrorStep   int            `json:"error_step,omitempty"`
	Attempt     int            `json:"attempt"`
	MaxAttempts int            `json:"max_attempts"`
	NextRetryAt *time.Time     `json:"next_retry_at,omitempty"`
	StartedAt   *time.Time     `json:"started_at,omitempty"`
	CompletedAt *time.Time     `json:"completed_at,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	Steps       []Step         `json:"steps,omitempty"`
}

type Step struct {
	ID          string         `json:"id"`
	RunID       string         `json:"run_id"`
	StepNumber  int            `json:"step_number"`
	StepName    string         `json:"step_name"`
	Agent       string         `json:"agent"`
	Status      StepStatus     `json:"status"`
	Input       map[string]any `json:"input"`
	Output      map[string]any `json:"output,omitempty"`
	StartedAt   *time.Time     `json:"started_at,omitempty"`
	CompletedAt *time.Time     `json:"completed_at,omitempty"`
	DurationMs  int            `json:"duration_ms,omitempty"`
	ErrorMsg    string         `json:"error_message,omitempty"`
	Attempt     int            `json:"attempt"`
	CreatedAt   time.Time      `json:"created_at"`
}

type ToolCall struct {
	ID         string         `json:"id"`
	StepID     string         `json:"step_id"`
	RunID      string         `json:"run_id"`
	ToolName   string         `json:"tool_name"`
	Input      map[string]any `json:"input"`
	Output     map[string]any `json:"output,omitempty"`
	Success    bool           `json:"success"`
	ErrorMsg   string         `json:"error_message,omitempty"`
	CalledAt   time.Time      `json:"called_at"`
	DurationMs int            `json:"duration_ms"`
}

// ─── Agent contract ───────────────────────────────────────────────────────────

type AgentInput struct {
	RunID   string         `json:"run_id"`
	StepID  string         `json:"step_id"`
	Goal    string         `json:"goal"`
	Params  map[string]any `json:"params"`
	Context map[string]any `json:"context"`
}

type AgentOutput struct {
	Success      bool           `json:"success"`
	Result       map[string]any `json:"result,omitempty"`
	ErrorCode    string         `json:"error_code,omitempty"`
	ErrorMsg     string         `json:"error_message,omitempty"`
	SuspendUntil *time.Time     `json:"suspend_until,omitempty"`
}

// Agent is implemented by every worker.
type Agent interface {
	Name() string
	Execute(ctx context.Context, input AgentInput) (AgentOutput, error)
}

// WorkflowStep defines one step in a workflow.
type WorkflowStep struct {
	Number     int
	Name       string
	Agent      string
	BuildInput func(ctx, rawInput map[string]any) map[string]any
	ShouldSkip func(ctx map[string]any) bool
	Compensate func(ctx context.Context, runCtx map[string]any) error
	MaxRetries int
}
