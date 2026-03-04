package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/domain"
	"github.com/laundryos/orchestrator/repository"
)

// Orchestrator drives workflow execution with fully durable state.
//
// Crash recovery guarantee:
//   Every step is checkpointed to Postgres BEFORE the agent is called.
//   On restart, FindResumable() returns in-progress runs and Execute()
//   skips already-completed steps, resuming from current_step.
type Orchestrator struct {
	repo      *repository.RunRepository
	agents    map[string]domain.Agent
	workflows map[string][]domain.WorkflowStep
	mu        sync.RWMutex
	log       *zap.Logger
}

func New(repo *repository.RunRepository, log *zap.Logger) *Orchestrator {
	return &Orchestrator{
		repo:      repo,
		agents:    make(map[string]domain.Agent),
		workflows: make(map[string][]domain.WorkflowStep),
		log:       log,
	}
}

func (o *Orchestrator) RegisterAgent(a domain.Agent) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.agents[a.Name()] = a
	o.log.Info("agent registered", zap.String("name", a.Name()))
}

func (o *Orchestrator) RegisterWorkflow(name string, steps []domain.WorkflowStep) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.workflows[name] = steps
	o.log.Info("workflow registered", zap.String("name", name), zap.Int("steps", len(steps)))
}

// ─── Trigger ──────────────────────────────────────────────────────────────────

type TriggerRequest struct {
	OrgID       string
	StoreID     string
	Workflow    string
	TriggerType string
	TriggerRef  string
	Input       map[string]any
	MaxAttempts int
}

// Trigger creates a new run and begins execution asynchronously.
// Returns the run ID immediately for correlation.
func (o *Orchestrator) Trigger(ctx context.Context, req TriggerRequest) (string, error) {
	if req.MaxAttempts == 0 {
		req.MaxAttempts = 3
	}

	o.mu.RLock()
	steps, ok := o.workflows[req.Workflow]
	o.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("workflow %q not registered", req.Workflow)
	}

	inputBytes, _ := json.Marshal(req.Input)
	run := &domain.Run{
		ID:          uuid.New().String(),
		OrgID:       req.OrgID,
		StoreID:     req.StoreID,
		Workflow:    req.Workflow,
		TriggerType: req.TriggerType,
		TriggerRef:  req.TriggerRef,
		Input:       inputBytes,
		Context:     make(map[string]any),
		MaxAttempts: req.MaxAttempts,
		Attempt:     1,
	}

	if err := o.repo.Create(ctx, run); err != nil {
		return "", fmt.Errorf("create run: %w", err)
	}

	o.log.Info("run created",
		zap.String("run_id", run.ID),
		zap.String("workflow", run.Workflow),
		zap.String("trigger_ref", run.TriggerRef),
	)

	// Execute asynchronously — caller gets run_id for polling
	go func() {
		execCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := o.execute(execCtx, run, steps); err != nil {
			o.log.Error("run failed",
				zap.String("run_id", run.ID),
				zap.String("workflow", run.Workflow),
				zap.Error(err),
			)
		}
	}()

	return run.ID, nil
}

// TriggerSync runs the workflow synchronously. Useful for webhooks that need a result.
func (o *Orchestrator) TriggerSync(ctx context.Context, req TriggerRequest) (*domain.Run, error) {
	if req.MaxAttempts == 0 {
		req.MaxAttempts = 3
	}

	o.mu.RLock()
	steps, ok := o.workflows[req.Workflow]
	o.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("workflow %q not registered", req.Workflow)
	}

	inputBytes, _ := json.Marshal(req.Input)
	run := &domain.Run{
		ID:          uuid.New().String(),
		OrgID:       req.OrgID,
		StoreID:     req.StoreID,
		Workflow:    req.Workflow,
		TriggerType: req.TriggerType,
		TriggerRef:  req.TriggerRef,
		Input:       inputBytes,
		Context:     make(map[string]any),
		MaxAttempts: req.MaxAttempts,
		Attempt:     1,
	}

	if err := o.repo.Create(ctx, run); err != nil {
		return nil, fmt.Errorf("create run: %w", err)
	}

	if err := o.execute(ctx, run, steps); err != nil {
		return run, err
	}
	return run, nil
}

// ─── Execution loop ───────────────────────────────────────────────────────────

func (o *Orchestrator) execute(ctx context.Context, run *domain.Run, steps []domain.WorkflowStep) error {
	o.repo.UpdateStatus(ctx, run.ID, domain.RunRunning, run.CurrentStep, run.Context)

	// Rebuild context from already-completed steps (crash resume path)
	completed := map[int]bool{}
	for _, s := range run.Steps {
		if s.Status == domain.StepCompleted {
			completed[s.StepNumber] = true
			for k, v := range s.Output {
				run.Context[k] = v
			}
		}
	}

	for _, step := range steps {
		// Conditional skip
		if step.ShouldSkip != nil && step.ShouldSkip(run.Context) {
			o.log.Info("step skipped",
				zap.String("run_id", run.ID),
				zap.String("step", step.Name),
			)
			continue
		}

		// Resume: skip completed steps
		if completed[step.Number] {
			o.log.Info("step already completed",
				zap.String("run_id", run.ID),
				zap.String("step", step.Name),
			)
			continue
		}

		if err := o.runStep(ctx, run, step); err != nil {
			retryAt := time.Now().Add(30 * time.Second)
			o.repo.MarkFailed(ctx, run.ID, "STEP_FAILED", err.Error(), step.Number, &retryAt)
			return fmt.Errorf("step[%s]: %w", step.Name, err)
		}

		// Check suspension after each step
		if run.Status == domain.RunSuspended {
			return nil
		}
	}

	o.repo.UpdateStatus(ctx, run.ID, domain.RunCompleted, len(steps), run.Context)
	o.log.Info("run completed",
		zap.String("run_id", run.ID),
		zap.String("workflow", run.Workflow),
	)
	return nil
}

func (o *Orchestrator) runStep(ctx context.Context, run *domain.Run, step domain.WorkflowStep) error {
	o.mu.RLock()
	agent, ok := o.agents[step.Agent]
	o.mu.RUnlock()
	if !ok {
		return fmt.Errorf("agent %q not registered", step.Agent)
	}

	// Build step input from run context
	stepInput := map[string]any{}
	if step.BuildInput != nil {
		rawInput := map[string]any{}
		json.Unmarshal(run.Input, &rawInput)
		stepInput = step.BuildInput(run.Context, rawInput)
	}

	// ── CHECKPOINT: write step as 'running' BEFORE calling agent ─────────
	// If process crashes here, on restart the step will be 'running'
	// which tells us exactly where to resume.
	s := &domain.Step{
		ID:         uuid.New().String(),
		RunID:      run.ID,
		StepNumber: step.Number,
		StepName:   step.Name,
		Agent:      step.Agent,
		Input:      stepInput,
		Attempt:    run.Attempt,
	}
	if err := o.repo.CreateStep(ctx, s); err != nil {
		return fmt.Errorf("checkpoint step: %w", err)
	}

	o.log.Info("step started",
		zap.String("run_id", run.ID),
		zap.String("step", step.Name),
		zap.String("agent", step.Agent),
	)

	// ── Call agent ────────────────────────────────────────────────────────
	output, err := agent.Execute(ctx, domain.AgentInput{
		RunID:   run.ID,
		StepID:  s.ID,
		Goal:    step.Name,
		Params:  stepInput,
		Context: run.Context,
	})

	if err != nil {
		o.repo.FailStep(ctx, s.ID, err.Error())
		return err
	}
	if !output.Success {
		o.repo.FailStep(ctx, s.ID, output.ErrorMsg)
		return fmt.Errorf("[%s] %s", output.ErrorCode, output.ErrorMsg)
	}

	// ── Persist output ────────────────────────────────────────────────────
	o.repo.CompleteStep(ctx, s.ID, output.Result)

	// Merge into shared context for downstream steps
	for k, v := range output.Result {
		run.Context[k] = v
	}
	run.CurrentStep = step.Number + 1
	o.repo.UpdateStatus(ctx, run.ID, domain.RunRunning, run.CurrentStep, run.Context)

	// Handle suspension (e.g. waiting for payment webhook)
	if output.SuspendUntil != nil {
		run.Status = domain.RunSuspended
		o.repo.UpdateStatus(ctx, run.ID, domain.RunSuspended, run.CurrentStep, run.Context)
		o.log.Info("run suspended",
			zap.String("run_id", run.ID),
			zap.Time("until", *output.SuspendUntil),
		)
	}

	o.log.Info("step completed",
		zap.String("run_id", run.ID),
		zap.String("step", step.Name),
	)
	return nil
}

// ─── Recovery ─────────────────────────────────────────────────────────────────

// Recover finds all interrupted runs and resumes them.
// Call on startup and every 30s via cron.
func (o *Orchestrator) Recover(ctx context.Context) {
	runs, err := o.repo.FindResumable(ctx)
	if err != nil {
		o.log.Error("recovery query failed", zap.Error(err))
		return
	}
	if len(runs) == 0 {
		return
	}

	o.log.Info("recovery: resuming runs", zap.Int("count", len(runs)))

	for _, run := range runs {
		o.mu.RLock()
		steps, ok := o.workflows[run.Workflow]
		o.mu.RUnlock()
		if !ok {
			o.log.Warn("recovery: unknown workflow", zap.String("workflow", run.Workflow))
			continue
		}

		fullRun, err := o.repo.Get(ctx, run.ID)
		if err != nil {
			o.log.Error("recovery: get run", zap.String("run_id", run.ID), zap.Error(err))
			continue
		}

		go func(r *domain.Run, s []domain.WorkflowStep) {
			execCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			if err := o.execute(execCtx, r, s); err != nil {
				o.log.Error("recovery: resume failed", zap.String("run_id", r.ID), zap.Error(err))
			}
		}(fullRun, steps)
	}
}

// Resume resumes a specific suspended run (e.g. after receiving a webhook).
func (o *Orchestrator) Resume(ctx context.Context, runID string, extraContext map[string]any) error {
	run, err := o.repo.Get(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status != domain.RunSuspended {
		return fmt.Errorf("run %s is not suspended (status: %s)", runID, run.Status)
	}

	o.mu.RLock()
	steps, ok := o.workflows[run.Workflow]
	o.mu.RUnlock()
	if !ok {
		return fmt.Errorf("workflow %q not registered", run.Workflow)
	}

	// Inject webhook data into context before resuming
	for k, v := range extraContext {
		run.Context[k] = v
	}

	go func() {
		execCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		o.execute(execCtx, run, steps)
	}()

	return nil
}

// GetRun returns a run by ID (for status polling).
func (o *Orchestrator) GetRun(ctx context.Context, id string) (*domain.Run, error) {
	return o.repo.Get(ctx, id)
}
