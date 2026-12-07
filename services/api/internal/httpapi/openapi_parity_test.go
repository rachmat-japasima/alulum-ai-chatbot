package httpapi

import (
	"bufio"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOpenAPIDocumentsEveryLiveRoute keeps the published contract honest: every
// route registered by NewRouter must be documented, and every documented
// operation must exist in the router. It also fails on unresolved local
// component references and missing external schema files; @redocly/cli in CI
// validates the rest of the document.
func TestOpenAPIDocumentsEveryLiveRoute(t *testing.T) {
	root := repoRoot(t)
	specPath := filepath.Join(root, "packages", "contracts", "openapi", "openapi.yaml")
	documented, fileRefs := parseOpenAPISpec(t, specPath)

	router := NewRouter(Dependencies{
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Environment: "test",
	})
	live := make(map[string]struct{})
	for _, route := range router.Routes() {
		live[route.Method+" "+normalizeRoutePath(route.Path)] = struct{}{}
	}
	if len(live) == 0 {
		t.Fatal("router registered no routes")
	}

	for route := range live {
		if _, ok := documented[route]; !ok {
			t.Errorf("live route %s is missing from %s", route, specPath)
		}
	}
	for operation := range documented {
		if _, ok := live[operation]; !ok {
			t.Errorf("OpenAPI operation %s has no matching router route", operation)
		}
	}

	for _, file := range fileRefs {
		resolved := filepath.Join(filepath.Dir(specPath), filepath.FromSlash(file))
		if _, err := os.Stat(resolved); err != nil {
			t.Errorf("OpenAPI references missing schema file %s", file)
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for range 8 {
		if _, err := os.Stat(filepath.Join(dir, "packages", "contracts", "openapi", "openapi.yaml")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("repository root not found")
	return ""
}

func normalizeRoutePath(path string) string {
	segments := strings.Split(path, "/")
	for index, segment := range segments {
		if strings.HasPrefix(segment, ":") {
			segments[index] = "{" + strings.TrimPrefix(segment, ":") + "}"
		}
	}
	return strings.Join(segments, "/")
}

// parseOpenAPISpec extracts the documented operations, local component ids, and
// external schema files from the spec. It reads the block-style YAML the spec
// already uses instead of pulling in a YAML dependency just for this test.
func parseOpenAPISpec(t *testing.T, path string) (map[string]struct{}, []string) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	operations := make(map[string]struct{})
	componentRefs := make(map[string]struct{})
	var declaredComponents = make(map[string]struct{})
	var fileRefs []string
	inPaths, inComponents := false, false
	section, currentPath := "", ""

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))

		switch {
		case line == "paths:":
			inPaths, inComponents = true, false
		case line == "components:":
			inPaths, inComponents = false, true
		case inPaths && indent == 2 && strings.HasPrefix(trimmed, "/") && strings.HasSuffix(trimmed, ":"):
			currentPath = strings.TrimSuffix(trimmed, ":")
		case inPaths && indent == 4:
			method := strings.TrimSuffix(trimmed, ":")
			switch method {
			case "get", "post", "put", "patch", "delete", "head", "options":
				operations[strings.ToUpper(method)+" "+currentPath] = struct{}{}
			}
		case inComponents && indent == 2 && strings.HasSuffix(trimmed, ":"):
			section = strings.TrimSuffix(trimmed, ":")
		case inComponents && indent == 4 && strings.HasSuffix(trimmed, ":"):
			declaredComponents[section+"/"+strings.TrimSuffix(trimmed, ":")] = struct{}{}
		}

		if index := strings.Index(line, "$ref: "); index >= 0 {
			ref := strings.Trim(strings.TrimSpace(line[index+len("$ref: "):]), `"`)
			if fields := strings.Fields(ref); len(fields) > 0 {
				ref = strings.Trim(fields[0], `"`)
			}
			if strings.HasPrefix(ref, "#/components/") {
				componentRefs[strings.TrimPrefix(ref, "#/components/")] = struct{}{}
			} else if ref != "" && !strings.Contains(ref, "://") {
				fileRefs = append(fileRefs, ref)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(operations) == 0 {
		t.Fatal("no operations parsed from OpenAPI spec")
	}
	for ref := range componentRefs {
		if _, ok := declaredComponents[ref]; !ok {
			t.Errorf("OpenAPI references undefined component %s", ref)
		}
	}
	return operations, fileRefs
}
