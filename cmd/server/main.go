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
	"github.com/danilminakov/nutrigrid-server/internal/handlers"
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

	dailylogStore := &dailylog.Store{DB: pool}

	var googleVerifier *auth.GoogleOIDCVerifier
	if cfg.GoogleOAuthClientID != "" {
		googleVerifier, err = auth.NewGoogleOIDCVerifier(cfg.GoogleOAuthClientID)
		if err != nil {
			logger.Error("Google OAuth config", "err", err)
			os.Exit(2)
		}
	}

	authH := &handlers.AuthHandler{
		DB:                   pool,
		SigningKey:           cfg.TokenSigningKey,
		GoogleVerifier:       googleVerifier,
		GoogleIdentityLinker: &auth.GoogleIdentityStore{DB: pool},
	}
	syncH := &handlers.SyncHandler{DB: pool}
	profileH := &handlers.ProfileHandler{DB: pool}
	logH := &handlers.LogHandler{Store: dailylogStore}
	weightH := &handlers.WeightHandler{Store: dailylogStore}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(slogRequest)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	if cfg.MCPPublicBaseURL != "" {
		mcpAuthH := handlers.NewMCPAuthHandler(
			pool,
			cfg.MCPPublicBaseURL,
			cfg.GoogleOAuthClientID,
			cfg.GoogleOAuthClientSecret,
			cfg.MCPTokenSigningKey,
			googleVerifier,
			cfg.MCPAllowedOrigins,
		)
		mcpAuthH.Mount(r)
		r.Handle("/mcp", handlers.NewMCPHTTPHandler(
			dailylogStore,
			mcpAuthH.VerifyToken,
			cfg.MCPPublicBaseURL,
			cfg.MCPPublicBaseURL+"/.well-known/oauth-protected-resource/mcp",
			cfg.MCPAllowedOrigins,
		))
	} else {
		r.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "MCP is not configured", http.StatusServiceUnavailable)
		}))
	}

	// ─── Recipe sharing (deferred track, bearer auth) ───────────────────────
	r.Post("/v1/auth/exchange", authH.Exchange)
	r.Group(func(r chi.Router) {
		r.Use(auth.Middleware(cfg.TokenSigningKey))

		r.Post("/v1/auth/google/link", authH.LinkGoogle)
		r.Post("/v1/sync/push", syncH.Push)
		r.Post("/v1/log/push", logH.Push)
		r.Get("/v1/muscle-groups", logH.MuscleGroups)
		r.Post("/v1/weight", weightH.Create)
		r.Get("/v1/weight/latest", weightH.Latest)
		r.Get("/v1/profile/{handle}", profileH.Get)
		r.Get("/v1/profile/{handle}/recipe/{localId}", profileH.Recipe)
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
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
