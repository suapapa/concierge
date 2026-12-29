// @title           Concierge API
// @version         1.0
// @description     A temporary file storage service with TTL support, PostgreSQL, and OIDC login (Keycloak, Google, etc.).

// @contact.name   Homin Lee
// @contact.url    https://github.com/suapapa
// @contact.email  ff4500@gmail.com

// @license.name  MIT
// @license.url   https://opensource.org/licenses/MIT

// @host      localhost:8080
// @BasePath  /api/v1

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Type "Bearer" followed by a space: legacy admin token file contents, or a per-user key starting with `concierge_` from POST /api-keys.

// @securityDefinitions.apikey SessionCookie
// @in cookie
// @name concierge_session
// @description Opaque session cookie set after successful OIDC login callback.

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/suapapa/concierge/docs"
	"github.com/suapapa/concierge/internal/auth"
	"github.com/suapapa/concierge/internal/config"
	"github.com/suapapa/concierge/internal/luggage"
	"github.com/suapapa/concierge/internal/luggagestore"
	"github.com/suapapa/concierge/internal/staticui"
	"github.com/suapapa/concierge/internal/store"
	swaggerfiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func main() {
	cfg := config.Default()
	flag.StringVar(&cfg.TmpDir, "t", cfg.TmpDir, "temporary directory")
	flag.IntVar(&cfg.SizeLimit, "l", cfg.SizeLimit, "size limit in bytes")
	flag.StringVar(&cfg.Port, "p", cfg.Port, "listen port")
	flag.BoolVar(&cfg.Release, "r", cfg.Release, "release mode")
	flag.StringVar(&cfg.TokenPath, "token", cfg.TokenPath, "path to legacy bearer token file")
	flag.DurationVar(&cfg.LuggageExpirySweepInterval, "luggage-expiry-sweep-interval", cfg.LuggageExpirySweepInterval, "in-process luggage expiry sweep period (0 disables; env CONCIERGE_LUGGAGE_EXPIRY_SWEEP_INTERVAL overrides)")
	flag.BoolVar(&cfg.LuggageExpirySweepOnce, "luggage-expiry-sweep-once", cfg.LuggageExpirySweepOnce, "run DB luggage expiry sweeps until drained then exit without HTTP (CronJob)")
	flag.IntVar(&cfg.LuggageExpirySweepBatch, "luggage-expiry-sweep-batch", cfg.LuggageExpirySweepBatch, "max keys per sweep query")
	flag.Parse()
	cfg.ApplyEnv()

	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "invalid config: %v\n", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(cfg.TmpDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "create temporary directory: %v\n", err)
		os.Exit(1)
	}

	appCtx, stopApp := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopApp()

	st, err := store.Connect(appCtx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		os.Exit(1)
	}
	defer st.Close()
	if err := st.Migrate(appCtx); err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
		os.Exit(1)
	}

	if cfg.LuggageBackfill {
		n, err := luggagestore.BackfillYAMLToDB(appCtx, st, cfg.TmpDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "luggage backfill: %v\n", err)
			os.Exit(1)
		}
		log.Printf("luggage backfill: imported %d objects from info.yaml", n)
	}

	refDB := st.ActiveRefDB()
	lmeta := &luggagestore.Meta{Store: st, TmpDir: cfg.TmpDir}
	svc := luggage.NewService(appCtx, cfg.TmpDir, cfg.SizeLimit, refDB, luggage.WithMetaStore(lmeta))

	if cfg.LuggageExpirySweepOnce {
		if err := runLuggageExpirySweepOnce(appCtx, svc, st, cfg.LuggageExpirySweepBatch); err != nil {
			fmt.Fprintf(os.Stderr, "luggage expiry sweep: %v\n", err)
			os.Exit(1)
		}
		log.Printf("luggage expiry sweep-once: completed")
		return
	}

	if cfg.LuggageExpirySweepInterval > 0 {
		startLuggageExpirySweepLoop(appCtx, svc, st, cfg.LuggageExpirySweepInterval, cfg.LuggageExpirySweepBatch)
	} else {
		startSessionCleanupLoop(appCtx, st, 15*time.Minute)
	}

	legacyToken, err := readBearerToken(cfg.TokenPath)
	if err != nil {
		log.Printf("token: %v", err)
	}

	oauthH, err := auth.NewOAuth(appCtx, &cfg, st)
	if err != nil {
		fmt.Fprintf(os.Stderr, "oauth: %v\n", err)
		os.Exit(1)
	}

	sessionCookieOpts := auth.SessionCookieOptions{
		Secure:  cfg.CookieSecure,
		TTL:     cfg.SessionTTL,
		Sliding: cfg.SessionSliding,
	}

	h := &Handlers{
		Svc:               svc,
		Store:             st,
		OAuth:             oauthH,
		LegacyToken:       legacyToken,
		SessionCookieOpts: sessionCookieOpts,
		ProviderName:      cfg.OIDCProviderName,
		CookieSecure:      cfg.CookieSecure,
		MaxUploadBytes:    cfg.SizeLimit,
	}

	r := newEngine(cfg.Release)

	api := r.Group("/api/v1")
	api.GET("/health", h.GetHealth)
	api.GET("/luggage/:key", h.GetLuggage)

	api.GET("/auth/login", oauthH.Start)
	api.GET("/auth/callback", oauthH.Callback)
	// Legacy route aliases for existing Google OAuth redirect URIs.
	api.GET("/auth/google", oauthH.Start)
	api.GET("/auth/google/callback", oauthH.Callback)
	api.GET("/auth/me", h.GetAuthMe)
	api.POST("/auth/logout", h.PostAuthLogout)

	protected := api.Group("")
	protected.Use(auth.RequireUserOrLegacy(legacyToken, st, st, sessionCookieOpts))
	protected.POST("/luggage", h.PostLuggage)
	protected.DELETE("/luggage/:key", h.DeleteLuggage)
	protected.GET("/stat", h.GetStat)
	protected.GET("/api-keys", h.GetAPIKeys)
	protected.POST("/api-keys", h.PostAPIKey)
	protected.DELETE("/api-keys/:id", h.DeleteAPIKey)
	protected.GET("/sessions", h.GetSessions)
	protected.DELETE("/sessions", h.DeleteSessions)
	protected.DELETE("/sessions/:id", h.DeleteSessionByID)

	admin := api.Group("/admin")
	admin.Use(auth.RequireUserOrLegacy(legacyToken, st, st, sessionCookieOpts))
	admin.Use(auth.RequireAdmin())
	admin.GET("/users", h.AdminListUsers)
	admin.PATCH("/users/:id", h.AdminPatchUser)

	if !cfg.Release {
		docs.SwaggerInfo.BasePath = "/api/v1"
		r.GET("/docs", func(c *gin.Context) {
			c.Redirect(http.StatusFound, "/swagger/index.html")
		})
		r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerfiles.Handler))
	}

	if staticui.Mount(r, cfg.StaticUIDir, cfg.Release) {
		log.Printf("serving dashboard static files from %s", cfg.StaticUIDir)
	} else {
		log.Printf("dashboard static UI not found at %s (build with: cd fe && npm run build)", cfg.StaticUIDir)
	}

	addr := ":" + cfg.Port
	srv := &http.Server{
		Addr:              addr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("server: %v", err)
			stopApp()
		}
	}()

	<-appCtx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown: %v", err)
	}
}

func runLuggageExpirySweepOnce(ctx context.Context, svc *luggage.Service, st *store.Store, batch int) error {
	const maxRounds = 100000
	for round := 0; round < maxRounds; round++ {
		examined, _, err := svc.SweepExpired(ctx, time.Now().UTC(), batch)
		if err != nil {
			return err
		}
		if examined == 0 {
			break
		}
		if round == maxRounds-1 {
			return fmt.Errorf("exceeded %d sweep rounds without emptying the expired queue", maxRounds)
		}
	}
	if _, err := st.DeleteExpiredSessions(ctx); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	return nil
}

func startLuggageExpirySweepLoop(ctx context.Context, svc *luggage.Service, st *store.Store, interval time.Duration, batch int) {
	if interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		run := func() {
			if _, _, err := svc.SweepExpired(ctx, time.Now().UTC(), batch); err != nil {
				log.Printf("luggage expiry sweep: %v", err)
			}
			if _, err := st.DeleteExpiredSessions(ctx); err != nil {
				log.Printf("session cleanup: %v", err)
			}
		}
		run()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

func startSessionCleanupLoop(ctx context.Context, st *store.Store, interval time.Duration) {
	if interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		run := func() {
			if _, err := st.DeleteExpiredSessions(ctx); err != nil {
				log.Printf("session cleanup: %v", err)
			}
		}
		run()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

func readBearerToken(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return strings.TrimSpace(string(b)), nil
}

func newEngine(release bool) *gin.Engine {
	r := gin.New()
	if release {
		gin.SetMode(gin.ReleaseMode)
		r.Use(gin.Recovery())
		return r
	}
	r.Use(gin.Logger(), gin.Recovery())
	return r
}
