package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/internal/analysis"
	"github.com/Juan-Barraza/refineryguard-core/internal/postgres"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := postgres.Open(ctx, postgres.URLFromEnv())
	if err != nil {
		return err
	}
	defer db.Close()
	timeout, err := duration("ANALYTICS_TIMEOUT", 120*time.Second, 10*time.Minute)
	if err != nil {
		return err
	}
	backoff, err := duration("ANALYTICS_RETRY_BACKOFF", 2*time.Second, time.Minute)
	if err != nil {
		return err
	}
	worker, err := analysis.NewWorker(analysis.Store{DB: db}, os.Getenv("ANALYTICS_URL"), os.Getenv("ANALYTICS_TOKEN"), timeout, backoff)
	if err != nil {
		return err
	}
	log.Print("refineryguard analysis worker ready")
	worker.Run(ctx)
	return nil
}

func duration(name string, fallback, max time.Duration) (time.Duration, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed < time.Millisecond || parsed > max {
		return 0, fmt.Errorf("%s debe ser una duración positiva de hasta %s", name, max)
	}
	return parsed, nil
}
