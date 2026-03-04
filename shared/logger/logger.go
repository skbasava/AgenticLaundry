package logger

import (
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"os"
)

// New builds a structured zap logger.
// In production: JSON output, Info level.
// In local/dev:  Console output, Debug level.
func New(serviceName, env string) (*zap.Logger, error) {
	var cfg zap.Config

	if env == "production" || env == "staging" {
		cfg = zap.NewProductionConfig()
		cfg.Level = zap.NewAtomicLevelAt(zapcore.InfoLevel)
	} else {
		cfg = zap.NewDevelopmentConfig()
		cfg.EncoderConfig.EncodeLevel = zapcore.CapitalColorLevelEncoder
	}

	cfg.OutputPaths = []string{"stdout"}
	cfg.ErrorOutputPaths = []string{"stderr"}

	log, err := cfg.Build()
	if err != nil {
		return nil, err
	}

	// Attach service name to every log line.
	log = log.With(
		zap.String("service", serviceName),
		zap.String("env", env),
		zap.Int("pid", os.Getpid()),
	)

	return log, nil
}

// Must panics if logger creation fails — used at startup only.
func Must(serviceName, env string) *zap.Logger {
	log, err := New(serviceName, env)
	if err != nil {
		panic("failed to initialize logger: " + err.Error())
	}
	return log
}
