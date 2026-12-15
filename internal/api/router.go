// Package api assembles the REST handler from the feature packages.
package api

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Gahyunlee23/duolune-server/gen/db"
	"github.com/Gahyunlee23/duolune-server/internal/auth"
	"github.com/Gahyunlee23/duolune-server/internal/circle"
	"github.com/Gahyunlee23/duolune-server/internal/entry"
	"github.com/Gahyunlee23/duolune-server/internal/httpx"
	"github.com/Gahyunlee23/duolune-server/internal/platform"
	"github.com/Gahyunlee23/duolune-server/internal/user"
)

func NewAuth(pool *pgxpool.Pool, cfg platform.Config, keysURL string) *auth.Service {
	return &auth.Service{
		Pool:       pool,
		Apple:      &auth.AppleVerifier{ClientID: cfg.AppleClientID, KeysURL: keysURL},
		Tokens:     httpx.Tokens{Secret: []byte(cfg.JWTSecret), TTL: cfg.AccessTTL},
		RefreshTTL: cfg.RefreshTTL,
	}
}

func NewHandler(pool *pgxpool.Pool, cfg platform.Config, authSvc *auth.Service) http.Handler {
	q := db.New(pool)
	authed := func(h http.HandlerFunc) http.Handler { return authSvc.Tokens.RequireUser(h) }
	once := func(h http.HandlerFunc) http.Handler {
		return authSvc.Tokens.RequireUser(httpx.Idempotent(q, cfg.IdempotencyTTL, h))
	}
	// The limiter sits outside idempotency so a 429 is never stored and replayed.
	redeem := func(h http.HandlerFunc) http.Handler {
		return authSvc.Tokens.RequireUser(httpx.RateLimit(10, 10*time.Minute, httpx.Idempotent(q, cfg.IdempotencyTTL, h)))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := pool.Ping(r.Context()); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	authSvc.Register(mux)
	mux.Handle("GET /v1/me", authSvc.Tokens.RequireUser(user.Me(q)))
	(&entry.Service{Pool: pool}).Register(mux, authed, once)
	(&circle.Service{Pool: pool}).Register(mux, authed, once, redeem)
	return httpx.Log(mux)
}
