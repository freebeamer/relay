package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/freebeamer/accounts/pkg/token"
	"github.com/freebeamer/relay/relay"
)

func serveCommand(args []string, stdout, stderr io.Writer) error {
	set := flag.NewFlagSet("serve", flag.ContinueOnError)
	set.SetOutput(stderr)
	addr := set.String("addr", ":8080", "address to listen on")
	dbPath := set.String("db", "freebeamer-relay.sqlite", "path to the SQLite database file")
	adminToken := set.String("admin-token", os.Getenv("FREEBEAMER_RELAY_ADMIN_TOKEN"), "admin bearer token (defaults to $FREEBEAMER_RELAY_ADMIN_TOKEN)")
	pruneAfter := set.Duration("prune-after", 30*time.Minute, "how long to retain samples before pruning")
	pruneInterval := set.Duration("prune-interval", 5*time.Minute, "how often to run the retention sweep")
	logRetention := set.Duration("log-retention", 30*24*time.Hour, "how long to keep device logs published for review")
	jwksURL := set.String("accounts-jwks-url", os.Getenv("FREEBEAMER_ACCOUNTS_JWKS_URL"), "accounts public keys; with --garage-id, members of that garage can use the operator routes with their access token")
	garageID := set.String("garage-id", os.Getenv("FREEBEAMER_GARAGE_ID"), "the garage this relay serves")
	if err := set.Parse(args); err != nil {
		return err
	}
	if *adminToken == "" {
		return errors.New("serve: --admin-token or $FREEBEAMER_RELAY_ADMIN_TOKEN is required")
	}

	if (*jwksURL == "") != (*garageID == "") {
		return errors.New("serve: --accounts-jwks-url and --garage-id go together")
	}
	var accountTokens relay.AccountTokens
	if *jwksURL != "" {
		accountTokens = token.NewRemoteVerifier(*jwksURL)
	}

	store, err := relay.NewSQLiteStore(*dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	server, err := relay.NewServer(*addr, relay.Config{
		Store:         store,
		AdminToken:    *adminToken,
		PruneAfter:    *pruneAfter,
		PruneInterval: *pruneInterval,
		LogRetention:  *logRetention,
		AccountTokens: accountTokens,
		GarageID:      *garageID,
	})
	if err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	fmt.Fprintf(stdout, "freebeamer-relay: listening on %s (db=%s)\n", *addr, *dbPath)
	if accountTokens != nil {
		fmt.Fprintf(stdout, "freebeamer-relay: accepting access tokens of garage %s (keys from %s)\n", *garageID, *jwksURL)
	}
	if err := server.Serve(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
