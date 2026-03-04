package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/domain"
)

type RunRepository struct {
	pool *pgxpool.Pool
	log  *zap.Logger
}

func NewRunRepository(pool *pgxpool.Pool, log *zap.Logger) *RunRepository {
	return &RunRepository{pool: pool, log: log}
}

func (r *RunRepository) Create(ctx context.Context, run *domain.Run) error {
	inputJSON, _ := json.Marshal(run.Input)
	ctxJSON, _ := json.Marshal(run.Context)
	_, err := r.pool.Exec(ctx, `
		INSERT INTO orchestration_runs
			(id,org_id,store_id,workflow,trigger_type,trigger_ref,
			 status,current_step,input,context,attempt,max_attempts,created_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'pending',0,$7,$8,1,$9,NOW(),NOW())`,
		run.ID, run.OrgID, run.StoreID, run.Workflow,
		run.TriggerType, run.TriggerRef,
		inputJSON, ctxJSON, run.MaxAttempts,
	)
	return err
}

func (r *RunRepository) Get(ctx context.Context, id string) (*domain.Run, error) {
	run := &domain.Run{}
	var inputJSON, ctxJSON []byte
	err := r.pool.QueryRow(ctx, `
		SELECT id,org_id,store_id,workflow,trigger_type,trigger_ref,
		       status,current_step,input,context,
		       COALESCE(error_code,''),COALESCE(error_message,''),COALESCE(error_step,0),
		       attempt,max_attempts,next_retry_at,
		       started_at,completed_at,created_at,updated_at
		FROM orchestration_runs WHERE id=$1`, id,
	).Scan(
		&run.ID, &run.OrgID, &run.StoreID, &run.Workflow,
		&run.TriggerType, &run.TriggerRef,
		&run.Status, &run.CurrentStep, &inputJSON, &ctxJSON,
		&run.ErrorCode, &run.ErrorMsg, &run.ErrorStep,
		&run.Attempt, &run.MaxAttempts, &run.NextRetryAt,
		&run.StartedAt, &run.CompletedAt, &run.CreatedAt, &run.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		return nil, fmt.Errorf("run %s not found", id)
	}
	if err != nil {
		return nil, err
	}
	json.Unmarshal(inputJSON, &run.Input)
	json.Unmarshal(ctxJSON, &run.Context)
	steps, _ := r.GetSteps(ctx, id)
	run.Steps = steps
	return run, nil
}

func (r *RunRepository) UpdateStatus(ctx context.Context, id string, status domain.RunStatus, step int, runCtx map[string]any) error {
	ctxJSON, _ := json.Marshal(runCtx)
	_, err := r.pool.Exec(ctx, `
		UPDATE orchestration_runs SET
			status       = $2,
			current_step = $3,
			context      = $4,
			started_at   = CASE WHEN $2='running'::orchestration_status AND started_at IS NULL THEN NOW() ELSE started_at END,
			completed_at = CASE WHEN $2 IN ('completed'::orchestration_status,'failed'::orchestration_status,'compensated'::orchestration_status) THEN NOW() ELSE completed_at END,
			updated_at   = NOW()
		WHERE id=$1`, id, status, step, ctxJSON)
	return err
}

func (r *RunRepository) MarkFailed(ctx context.Context, id, code, msg string, step int, retryAt *time.Time) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE orchestration_runs SET
			status        = CASE WHEN attempt < max_attempts THEN 'pending'::orchestration_status ELSE 'failed'::orchestration_status END,
			error_code    = $2,
			error_message = $3,
			error_step    = $4,
			next_retry_at = $5,
			attempt       = attempt+1,
			updated_at    = NOW()
		WHERE id=$1`, id, code, msg, step, retryAt)
	return err
}

func (r *RunRepository) FindResumable(ctx context.Context) ([]*domain.Run, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id,org_id,store_id,workflow,trigger_type,trigger_ref,
		       status,current_step,input,context,attempt,max_attempts,created_at,updated_at
		FROM orchestration_runs
		WHERE status IN ('running','pending')
		  AND (next_retry_at IS NULL OR next_retry_at <= NOW())
		ORDER BY created_at ASC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var runs []*domain.Run
	for rows.Next() {
		run := &domain.Run{}
		var inputJSON, ctxJSON []byte
		if err := rows.Scan(
			&run.ID, &run.OrgID, &run.StoreID, &run.Workflow,
			&run.TriggerType, &run.TriggerRef,
			&run.Status, &run.CurrentStep, &inputJSON, &ctxJSON,
			&run.Attempt, &run.MaxAttempts, &run.CreatedAt, &run.UpdatedAt,
		); err != nil {
			continue
		}
		json.Unmarshal(inputJSON, &run.Input)
		json.Unmarshal(ctxJSON, &run.Context)
		runs = append(runs, run)
	}
	return runs, nil
}

// ─── Steps ────────────────────────────────────────────────────────────────────

func (r *RunRepository) CreateStep(ctx context.Context, s *domain.Step) error {
	inputJSON, _ := json.Marshal(s.Input)
	_, err := r.pool.Exec(ctx, `
		INSERT INTO orchestration_steps
			(id,run_id,step_number,step_name,agent,status,input,attempt,started_at,created_at)
		VALUES ($1,$2,$3,$4,$5,'running',$6,$7,NOW(),NOW())`,
		s.ID, s.RunID, s.StepNumber, s.StepName, s.Agent, inputJSON, s.Attempt)
	return err
}

func (r *RunRepository) CompleteStep(ctx context.Context, stepID string, output map[string]any) error {
	outJSON, _ := json.Marshal(output)
	_, err := r.pool.Exec(ctx, `
		UPDATE orchestration_steps SET
			status='completed', output=$2,
			completed_at=NOW(),
			duration_ms=EXTRACT(EPOCH FROM (NOW()-started_at))*1000
		WHERE id=$1`, stepID, outJSON)
	return err
}

func (r *RunRepository) FailStep(ctx context.Context, stepID, msg string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE orchestration_steps SET
			status='failed', error_message=$2,
			completed_at=NOW(),
			duration_ms=EXTRACT(EPOCH FROM (NOW()-started_at))*1000
		WHERE id=$1`, stepID, msg)
	return err
}

func (r *RunRepository) GetSteps(ctx context.Context, runID string) ([]domain.Step, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id,run_id,step_number,step_name,agent,status,
		       input,output,started_at,completed_at,duration_ms,
		       COALESCE(error_message,''),attempt,created_at
		FROM orchestration_steps WHERE run_id=$1 ORDER BY step_number,attempt`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var steps []domain.Step
	for rows.Next() {
		s := domain.Step{}
		var inJSON, outJSON []byte
		rows.Scan(&s.ID, &s.RunID, &s.StepNumber, &s.StepName, &s.Agent, &s.Status,
			&inJSON, &outJSON, &s.StartedAt, &s.CompletedAt, &s.DurationMs,
			&s.ErrorMsg, &s.Attempt, &s.CreatedAt)
		json.Unmarshal(inJSON, &s.Input)
		json.Unmarshal(outJSON, &s.Output)
		steps = append(steps, s)
	}
	return steps, nil
}

func (r *RunRepository) LogToolCall(ctx context.Context, tc *domain.ToolCall) error {
	inJSON, _ := json.Marshal(tc.Input)
	outJSON, _ := json.Marshal(tc.Output)
	_, err := r.pool.Exec(ctx, `
		INSERT INTO agent_tool_calls
			(id,step_id,run_id,tool_name,tool_input,tool_output,success,error_message,called_at,duration_ms)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NOW(),$9)`,
		uuid.New().String(), tc.StepID, tc.RunID, tc.ToolName,
		inJSON, outJSON, tc.Success, tc.ErrorMsg, tc.DurationMs)
	return err
}
