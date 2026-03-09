package main

import (
	"context"
	"log"
	"os/signal"
	"syscall"

	adapterlighter "github.com/SpaceCadetOG/lighter-cloud-bot/backend/adapters/lighter"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/appenv"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/livelite"
)

func main() {
	appenv.LoadDotEnv()

	client, err := adapterlighter.NewFromEnv()
	if err != nil {
		log.Fatalf("init lighter adapter: %v", err)
	}

	cfg := livelite.LoadConfigFromEnv()
	runtime := livelite.NewRuntime(client, cfg)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Printf(
		"starting live-lite interval=%s execution_enabled=%t dry_run=%t adapter_mode=%s",
		cfg.Interval,
		cfg.EnableExecution,
		cfg.DryRun,
		client.ExecutionMode(),
	)

	if err := runtime.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatalf("run live-lite: %v", err)
	}
}
