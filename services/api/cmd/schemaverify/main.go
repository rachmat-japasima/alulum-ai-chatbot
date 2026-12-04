package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func main() {
	expected := flag.Int64("expected", 0, "exact required migration version")
	flag.Parse()
	if *expected <= 0 {
		fmt.Fprintln(os.Stderr, "-expected must be a positive migration version")
		os.Exit(2)
	}
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		fmt.Fprintln(os.Stderr, "DATABASE_URL is required")
		os.Exit(2)
	}
	client, err := database.Open(context.Background(), databaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer client.Close()
	if err := database.NewSchemaChecker(client.SQL, *expected).Check(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("database migration verified: version=%d dirty=false\n", *expected)
}
