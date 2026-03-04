package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/laundryos/shared/config"
	"go.uber.org/zap"
)

// NewPool creates a pgx connection pool with health check.
// Panics on failure — database connectivity is required at startup.
func NewPool(ctx context.Context, cfg config.DBConfig, log *zap.Logger) (*pgxpool.Pool, error) {
	poolCfg, err := pgxpool.ParseConfig(cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("parse db config: %w", err)
	}

	poolCfg.MaxConns = int32(cfg.MaxOpenConns)
	poolCfg.MinConns = int32(cfg.MaxIdleConns)
	poolCfg.MaxConnLifetime = 30 * time.Minute
	poolCfg.MaxConnIdleTime = 5 * time.Minute
	poolCfg.HealthCheckPeriod = 1 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	// Verify connectivity
	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("ping database: %w", err)
	}

	log.Info("database connected",
		zap.String("host", cfg.Host),
		zap.String("name", cfg.Name),
		zap.Int("max_conns", cfg.MaxOpenConns),
	)

	return pool, nil
}

// SetTenantContext sets the Postgres session variables that activate RLS policies.
// Must be called on every connection before any query.
func SetTenantContext(ctx context.Context, pool *pgxpool.Pool, orgID, storeID, role string) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire conn: %w", err)
	}
	defer conn.Release()

	_, err = conn.Exec(ctx, `
		SELECT
			set_config('app.current_org_id',   $1, true),
			set_config('app.current_store_id', $2, true),
			set_config('app.current_role',     $3, true)
	`, orgID, storeID, role)
	return err
}
