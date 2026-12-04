package migrations

import (
	"io/fs"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLatestVersionComesFromEmbeddedMigrationFiles(t *testing.T) {
	version, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.Glob(Files, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	var want int64
	for _, name := range entries {
		prefix, _, ok := strings.Cut(name, "_")
		if !ok {
			continue
		}
		parsed, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if parsed > want {
			want = parsed
		}
	}
	if version != want || version == 0 {
		t.Fatalf("latest migration version = %d, want source maximum %d", version, want)
	}
}

func TestLatestVersionRejectsUnpairedOrEmptyMigrations(t *testing.T) {
	tests := []struct {
		name string
		fsys fstest.MapFS
	}{
		{name: "empty", fsys: fstest.MapFS{}},
		{name: "unpaired", fsys: fstest.MapFS{"000001_initial.up.sql": {Data: []byte("SELECT 1")}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := latestVersion(test.fsys); err == nil {
				t.Fatal("expected migration source validation error")
			}
		})
	}
}
