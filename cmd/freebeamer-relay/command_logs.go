package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/freebeamer/relay/relay"
)

const logsUsage = "usage: freebeamer-relay logs list [--db PATH] [--client ID] [--limit N] | logs get CLIENT_ID UPLOAD_ID [--db PATH]"

// logsCommand reviews connection logs that phones published (POST
// /v1/logs), reading the database directly like `client list`.
func logsCommand(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(logsUsage)
	}
	switch args[0] {
	case "list":
		set := flag.NewFlagSet("logs list", flag.ContinueOnError)
		set.SetOutput(stderr)
		dbPath := set.String("db", "freebeamer-relay.sqlite", "path to the SQLite database file")
		client := set.String("client", "", "only this client ID")
		limit := set.Int("limit", 50, "maximum number of logs")
		if err := set.Parse(args[1:]); err != nil {
			return err
		}
		store, err := relay.NewSQLiteStore(*dbPath)
		if err != nil {
			return err
		}
		defer store.Close()
		logs, err := store.ListDeviceLogs(context.Background(), *client, *limit)
		if err != nil {
			return err
		}
		for _, l := range logs {
			fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%d bytes\t%s\n",
				l.ReceivedAt.Format("2006-01-02T15:04:05Z07:00"), l.ClientID, l.ClientName, l.UploadID, l.Size, l.Reason)
		}
		return nil
	case "get":
		set := flag.NewFlagSet("logs get", flag.ContinueOnError)
		set.SetOutput(stderr)
		dbPath := set.String("db", "freebeamer-relay.sqlite", "path to the SQLite database file")
		positional := []string{}
		rest := args[1:]
		for len(rest) > 0 {
			if err := set.Parse(rest); err != nil {
				return err
			}
			rest = set.Args()
			if len(rest) > 0 {
				positional = append(positional, rest[0])
				rest = rest[1:]
			}
		}
		if len(positional) != 2 {
			return errors.New(logsUsage)
		}
		store, err := relay.NewSQLiteStore(*dbPath)
		if err != nil {
			return err
		}
		defer store.Close()
		entry, err := store.GetDeviceLog(context.Background(), positional[0], positional[1])
		if err != nil {
			return err
		}
		_, err = io.WriteString(stdout, entry.Body)
		return err
	}
	return errors.New(logsUsage)
}
