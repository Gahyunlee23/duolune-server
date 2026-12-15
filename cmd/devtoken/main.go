// Command devtoken prints a session for a seeded test user. Local only.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/google/uuid"

	"github.com/Gahyunlee23/duolune-server/gen/db"
	"github.com/Gahyunlee23/duolune-server/internal/api"
	"github.com/Gahyunlee23/duolune-server/internal/auth"
	"github.com/Gahyunlee23/duolune-server/internal/platform"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	name := flag.String("user", "", "stella or yichen")
	flag.Parse()
	cfg, err := platform.LoadConfig()
	if err != nil {
		return err
	}
	if cfg.Env != "local" {
		return errors.New("devtoken only runs with APP_ENV=local")
	}
	ctx := context.Background()
	pool, err := platform.OpenDB(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	// Only "dev:" accounts, so a real user can never be impersonated with this tool.
	rows, err := pool.Query(ctx, "SELECT id FROM users WHERE apple_sub = 'dev:' || $1", *name)
	if err != nil {
		return err
	}
	var id uuid.UUID
	found := rows.Next()
	if found {
		err = rows.Scan(&id)
	}
	rows.Close()
	if err != nil || !found {
		return fmt.Errorf("no test user %q (run `make seed`)", *name)
	}
	u, err := db.New(pool).GetActiveUser(ctx, id)
	if err != nil {
		return err
	}
	svc := api.NewAuth(pool, cfg, auth.AppleKeysURL)
	session, err := svc.IssueSession(ctx, u)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(session)
}
