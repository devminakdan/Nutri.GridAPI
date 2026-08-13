// mint-invite creates (or rotates) an invite code for a handle.
//
//	DATABASE_URL=... go run ./cmd/mint-invite -handle=denis
//
// Prints the plaintext code to stdout. Give it to the user; they paste it
// once into the app and never see it again.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
	"github.com/danilminakov/nutrigrid-server/internal/db"
)

func main() {
	handle := flag.String("handle", "", "user handle, e.g. denis")
	flag.Parse()

	if *handle == "" {
		fmt.Fprintln(os.Stderr, "-handle is required")
		os.Exit(2)
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is required")
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := db.Open(ctx, dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "db:", err)
		os.Exit(1)
	}
	defer pool.Close()

	code, err := auth.NewInviteCode()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
	hash, err := auth.HashInvite(code)
	if err != nil {
		fmt.Fprintln(os.Stderr, "hash:", err)
		os.Exit(1)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO users (handle, token_hash) VALUES ($1, $2)
		ON CONFLICT (handle) DO UPDATE SET token_hash = EXCLUDED.token_hash`,
		*handle, hash)
	if err != nil {
		fmt.Fprintln(os.Stderr, "insert:", err)
		os.Exit(1)
	}

	fmt.Printf("handle: %s\ncode:   %s\n", *handle, code)
}
