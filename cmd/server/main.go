package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
	"github.com/danilminakov/nutrigrid-server/internal/config"
	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
	"github.com/danilminakov/nutrigrid-server/internal/db"
	"github.com/danilminakov/nutrigrid-server/internal/gemini"
	"github.com/danilminakov/nutrigrid-server/internal/handlers"
	"github.com/danilminakov/nutrigrid-server/internal/plan"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("config", "err", err)
		os.Exit(2)
	}

	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("db open", "err", err)
		os.Exit(2)
	}
	defer pool.Close()

	// models[0] is the primary (GEMINI_MODEL); the rest are the
	// GEMINI_FALLBACK_MODELS chain, tried in order on 429/503 — see
	// internal/gemini.Client.generateJSON.
	geminiModels := append([]string{cfg.GeminiModel}, cfg.GeminiFallbackModels...)
	gem, err := gemini.New(
		ctx,
		cfg.GeminiAPIKey,
		geminiModels,
		time.Duration(cfg.PlanTimeout+30)*time.Second,
	)
	if err != nil {
		logger.Error("gemini client", "err", err)
		os.Exit(2)
	}

	planStore := &plan.Store{DB: pool}
	planWorker := &plan.Worker{
		Store:   planStore,
		Gen:     gem,
		Timeout: time.Duration(cfg.PlanTimeout) * time.Second,
	}
	if n, err := planStore.SweepStale(ctx, 3*time.Minute); err != nil {
		logger.Warn("plan: sweep on startup failed", "err", err)
	} else if n > 0 {
		logger.Info("plan: reaped stale pending jobs", "count", n)
	}

	dailylogStore := &dailylog.Store{DB: pool}

	authH := &handlers.AuthHandler{DB: pool, SigningKey: cfg.TokenSigningKey}
	syncH := &handlers.SyncHandler{DB: pool}
	profileH := &handlers.ProfileHandler{DB: pool}
	recH := &handlers.RecognizeHandler{Gemini: gem}
	planH := &handlers.PlanHandler{Store: planStore, Worker: planWorker}
	analyzeH := &handlers.AnalyzeHandler{Gemini: gem}
	logH := &handlers.LogHandler{Store: dailylogStore}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(slogRequest)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// ─── AI (per docs/backend-contract.md, shared-secret via X-Api-Key —
	// no user identity here, so a bearer token doesn't fit) ─────────────────
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireSharedSecret(cfg.AISharedSecret))

		r.Route("/v1/plan", func(r chi.Router) {
			r.Post("/week", planH.Start)
			r.Get("/{planId}", planH.Status)
		})
		r.Route("/v1/recognize", func(r chi.Router) {
			r.Post("/dish", recH.Dish)
			r.Post("/label", recH.Label)
		})
		r.Post("/v1/meal/analyze", analyzeH.Meal)
		r.Post("/v1/workout/analyze", analyzeH.Workout)
	})

	// ─── Recipe sharing (deferred track, bearer auth) ───────────────────────
	r.Post("/v1/auth/exchange", authH.Exchange)
	r.Group(func(r chi.Router) {
		r.Use(auth.Middleware(cfg.TokenSigningKey))

		r.Post("/v1/sync/push", syncH.Push)
		r.Post("/v1/log/push", logH.Push)
		r.Get("/v1/profile/{handle}", profileH.Get)
		r.Get("/v1/profile/{handle}/recipe/{localId}", profileH.Recipe)
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		// /v1/recognize/* is the longest synchronous request; /v1/plan/week
		// returns 202 immediately, real work runs in a detached goroutine.
		WriteTimeout: time.Duration(cfg.RecognizeTimeout+15) * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		logger.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("listen", "err", err)
			os.Exit(1)
		}
	}()

	<-stop
	logger.Info("shutdown initiated")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown", "err", err)
	}
}

// slogRequest logs one JSON line per request through slog.
func slogRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		slog.Info("http",
			"method", r.Method,
			"path", r.URL.Path,
			"status", ww.Status(),
			"dur_ms", time.Since(start).Milliseconds(),
		)
	})
}
