package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/deadletter"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

const commandTimeout = 30 * time.Second

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: dead-letter <list|inspect|requeue> [flags]")
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)

	queue := flags.String("queue", "", "queue: inbound, outbox, or all (list only)")
	status := flags.String("status", deadletter.StatusDeadLettered, "status filter (list only)")
	errorCode := flags.String("error-code", "", "exact error code filter (list only)")
	limit := flags.Int("limit", 50, "maximum rows per queue (1-200)")
	idValue := flags.String("id", "", "single row UUID (inspect/requeue only)")
	actor := flags.String("actor", "", "named operator/actor recorded in audit metadata (requeue only)")
	reason := flags.String("reason", "", "operator reason recorded in audit metadata (requeue only)")
	dryRun := flags.Bool("dry-run", false, "validate and report without mutating or writing audit (requeue only)")

	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}

	var (
		listParams    deadletter.ListParams
		requeueParams deadletter.RequeueParams
		inspectQueue  string
		inspectID     uuid.UUID
	)
	switch command {
	case "list":
		if *limit < 1 || *limit > 200 {
			return errors.New("--limit must be between 1 and 200")
		}
		listParams = deadletter.ListParams{Queue: *queue, Status: *status, ErrorCode: *errorCode, Limit: *limit}
	case "inspect":
		if strings.TrimSpace(*queue) == "" {
			return errors.New("--queue is required")
		}
		parsed, err := requiredID(*idValue)
		if err != nil {
			return err
		}
		inspectQueue, inspectID = strings.TrimSpace(*queue), parsed
	case "requeue":
		if strings.TrimSpace(*queue) == "" {
			return errors.New("--queue is required")
		}
		parsed, err := requiredID(*idValue)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*actor) == "" {
			return errors.New("--actor is required")
		}
		if strings.TrimSpace(*reason) == "" {
			return errors.New("--reason is required")
		}
		requeueParams = deadletter.RequeueParams{
			Queue: strings.TrimSpace(*queue), ID: parsed,
			Actor: *actor, Reason: *reason, DryRun: *dryRun,
		}
	default:
		return fmt.Errorf("unknown command %q", command)
	}

	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	client, err := database.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	service := deadletter.NewService(client.DB)

	switch command {
	case "list":
		result, err := service.List(ctx, listParams)
		if err != nil {
			return err
		}
		return writeJSON(stdout, result)
	case "inspect":
		result, err := service.Inspect(ctx, inspectQueue, inspectID)
		if err != nil {
			return err
		}
		return writeJSON(stdout, result)
	default:
		result, err := service.Requeue(ctx, requeueParams)
		if err != nil {
			return err
		}
		return writeJSON(stdout, result)
	}
}

func requiredID(raw string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil || parsed == uuid.Nil {
		return uuid.Nil, errors.New("--id must be a valid non-nil UUID")
	}
	return parsed, nil
}

func writeJSON(writer io.Writer, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = writer.Write(append(encoded, '\n'))
	return err
}
