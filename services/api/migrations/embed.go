package migrations

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
)

// Files is embedded into the migrate command so deployed migrations are
// versioned with the application image.
//
//go:embed *.up.sql *.down.sql
var Files embed.FS

var migrationName = regexp.MustCompile(`^(\d+)_[^/]+\.up\.sql$`)

// LatestVersion returns the highest version paired by the embedded up and down
// migration files. The API uses it as its schema compatibility boundary.
func LatestVersion() (int64, error) {
	return latestVersion(Files)
}

func latestVersion(fsys fs.FS) (int64, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return 0, fmt.Errorf("read embedded migrations: %w", err)
	}

	versions := make(map[int64]struct{})
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		match := migrationName.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		version, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil || version <= 0 {
			return 0, fmt.Errorf("invalid embedded migration name %q", entry.Name())
		}
		downName := entry.Name()[:len(entry.Name())-len(".up.sql")] + ".down.sql"
		if _, err := fs.Stat(fsys, downName); err != nil {
			return 0, fmt.Errorf("migration %d has no matching down file", version)
		}
		versions[version] = struct{}{}
	}

	if len(versions) == 0 {
		return 0, fmt.Errorf("no embedded migrations found")
	}
	var latest int64
	for version := range versions {
		if version > latest {
			latest = version
		}
	}
	return latest, nil
}
