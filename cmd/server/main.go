// Command server is the entrypoint for the alert event router service.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"alert-event-router/internal/audit"
	"alert-event-router/internal/config"
	"alert-event-router/internal/delivery"
	"alert-event-router/internal/event"
	"alert-event-router/internal/httpapi"
	"alert-event-router/internal/ratelimit"
	"alert-event-router/internal/store"
	"alert-event-router/internal/web"
	"alert-event-router/internal/worker"
)

func main() {
	cfg := config.Load()

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	registry := delivery.NewRegistry(
		delivery.NewEmailSender(),
		delivery.NewSMSSender(),
		delivery.NewWebhookSender(),
	)
	limiters := ratelimit.NewRegistry(ratelimit.DefaultConfig())
	auditLog := audit.NewLogger(st)
	evSvc := event.NewService(st, st, registry, auditLog, cfg.ClockSkew).WithLimiter(limiters)

	handler := httpapi.New(httpapi.Deps{
		Store:    st,
		Event:    evSvc,
		Audit:    auditLog,
		Registry: registry,
		Limiter:  limiters,
	})

	// Background retry worker with exponential backoff and escalation.
	workerCfg := worker.DefaultConfig()
	workerCfg.MaxAttempts = cfg.RetryMaxAttempts
	workerCfg.BaseDelay = time.Duration(cfg.RetryBaseDelay) * time.Second
	workerCfg.MaxDelay = time.Duration(cfg.RetryMaxDelay) * time.Second
	retryWorker := worker.New(st, registry, workerCfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go retryWorker.Run(ctx)

	mux := http.NewServeMux()
	mux.Handle("/", web.Handler())
	mux.Handle("/api/", handler)
	mux.HandleFunc("/healthz", handler.ServeHTTP)

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: mux,
	}

	go func() {
		log.Printf("listening on %s", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	cancel()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}
