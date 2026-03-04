module github.com/laundryos/orchestrator

go 1.22

require (
	github.com/laundryos/shared v0.0.0
	github.com/jackc/pgx/v5 v5.5.5
	github.com/redis/go-redis/v9 v9.5.1
	github.com/twmb/franz-go v1.16.1
	go.uber.org/zap v1.27.0
	github.com/google/uuid v1.6.0
	github.com/gin-gonic/gin v1.9.1
	github.com/robfig/cron/v3 v3.0.1
)

replace github.com/laundryos/shared => ../shared
