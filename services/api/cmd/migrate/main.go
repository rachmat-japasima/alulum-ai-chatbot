package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	migratepostgres "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/migrations"
)

func main() {
	direction := flag.String("direction", "up", "migration direction: up, down, or verify")
	steps := flag.Int("steps", 0, "number of steps; zero applies all available migrations")
	flag.Parse()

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

	source, err := iofs.New(fs.FS(migrations.Files), ".")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	driver, err := migratepostgres.WithInstance(client.SQL, &migratepostgres.Config{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	migrator, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *direction == "verify" {
		expected, err := migrations.LatestVersion()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		version, dirty, err := migrator.Version()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if dirty || int64(version) != expected {
			fmt.Fprintf(os.Stderr, "database migration mismatch: version=%d dirty=%t expected=%d\n", version, dirty, expected)
			os.Exit(1)
		}
		fmt.Printf("database migration verified: version=%d dirty=false\n", version)
		return
	}

	switch *direction {
	case "up":
		if *steps > 0 {
			err = migrator.Steps(*steps)
		} else {
			err = migrator.Up()
		}
	case "down":
		if *steps <= 0 {
			err = errors.New("down migrations require -steps greater than zero")
		} else {
			err = migrator.Steps(-*steps)
		}
	default:
		err = fmt.Errorf("unsupported direction %q", *direction)
	}
	if errors.Is(err, migrate.ErrNoChange) {
		fmt.Println("database schema is current")
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	version, dirty, versionErr := migrator.Version()
	if errors.Is(versionErr, migrate.ErrNilVersion) {
		fmt.Println("database migration complete: version=0 dirty=false")
		return
	}
	if versionErr != nil {
		fmt.Fprintln(os.Stderr, versionErr)
		os.Exit(1)
	}
	fmt.Printf("database migration complete: version=%d dirty=%t\n", version, dirty)
}
