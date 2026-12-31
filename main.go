package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Config is read once from the environment at startup.
type Config struct {
	Root        string
	Addr        string
	MaxMB       int64
	ReadOnly    bool
	TrashDays   int64
	ShareSecret string
	ShareHost   string
	ShareBase   string
	ShareTTL    time.Duration
}

const (
	envRoot          = "BUCKET_ROOT"
	envAddr          = "BUCKET_ADDR"
	envMaxMB         = "BUCKET_MAX_MB"
	envReadOnly      = "BUCKET_READONLY"
	envTrashDays     = "BUCKET_TRASH_DAYS"
	envShareSecret   = "BUCKET_SHARE_SECRET"
	envShareHost     = "BUCKET_SHARE_HOST"
	envShareBase     = "BUCKET_SHARE_BASE_URL"
	envShareTTLHours = "BUCKET_SHARE_TTL_HOURS"
	defaultRoot      = "data"
	defaultAddr      = ":8080"
	defaultMaxMB     = 1024
	defaultShareTTL  = 168
	shutdownTimeout  = 5 * time.Second
	headerTimeout    = 10 * time.Second
	idleTimeout      = 120 * time.Second
	maxHeaderBytes   = 64 << 10
)

func loadConfig() Config {
	return Config{
		Root:        envOr(envRoot, defaultRoot),
		Addr:        envOr(envAddr, defaultAddr),
		MaxMB:       envInt(envMaxMB, defaultMaxMB),
		ReadOnly:    envBool(envReadOnly),
		TrashDays:   envInt(envTrashDays, defaultTrashDays),
		ShareSecret: os.Getenv(envShareSecret),
		ShareHost:   os.Getenv(envShareHost),
		ShareBase:   os.Getenv(envShareBase),
		ShareTTL:    time.Duration(envInt(envShareTTLHours, defaultShareTTL)) * time.Hour,
	}
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int64) int64 {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func main() {
	cfg := loadConfig()
	if err := os.MkdirAll(cfg.Root, 0o755); err != nil {
		log.Fatalf("create root: %v", err)
	}

	store, err := NewStore(cfg.Root, cfg.MaxMB<<20)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	store.SetTrashDays(cfg.TrashDays)
	_, _ = store.Trash() // purge expired trash on startup

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: newRouterCfg(store, routerConfig{
			ReadOnly:    cfg.ReadOnly,
			ShareSecret: cfg.ShareSecret,
			ShareHost:   cfg.ShareHost,
			ShareBase:   cfg.ShareBase,
			ShareTTL:    cfg.ShareTTL,
		}),
		ReadHeaderTimeout: headerTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	// Server runs in its own goroutine so main can wait for a stop signal.
	go func() {
		log.Printf("filebucket listening on %s root=%s", cfg.Addr, store.Root())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serve: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
