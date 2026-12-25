package httpapi

import (
	"bufio"
	"bytes"
	"fmt"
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
	documented, fileRefs, err := parseOpenAPISpec(specPath)
	if err != nil {
		t.Fatalf("parse %s: %v", specPath, err)
	}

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

// TestOpenAPIParserRejectsUnsupportedLayout guards the guard: the parity test
// only sees block-style paths, so anything that could hide an operation from
// the parser must fail loudly instead of quietly shrinking the comparison.
func TestOpenAPIParserRejectsUnsupportedLayout(t *testing.T) {
	cases := map[string]string{
		"flow-style paths":         "paths: {}\n",
		"inline path item":         "paths:\n  /x: {get: {}}\n",
		"quoted path key":          "paths:\n  \"/x\":\n    get:\n",
		"quoted method key":        "paths:\n  /x:\n    get:\n    \"put\":\n",
		"quoted method indented 6": "paths:\n  /x:\n    get:\n      \"put\":\n",
		"wrongly indented path":    "paths:\n    /x:\n      get:\n",
		"anchored path item":       "paths:\n  /x: &item\n    get:\n",
		"path-item ref":            "paths:\n  /x:\n    $ref: \"#/components/pathItems/X\"\n",
		"method at wrong indent":   "paths:\n  /x:\n  get:\n",
		"method indented six":      "paths:\n  /x:\n    get:\n      post:\n",
		"commented method indent6": "paths:\n  /x:\n    get:\n      post:  # hidden\n",
		"tab indented path":        "paths:\n\t/x:\n\t\tget:\n",
		"inline operation mapping": "paths:\n  /x:\n    get: {}\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			specPath := filepath.Join(t.TempDir(), "openapi.yaml")
			if err := os.WriteFile(specPath, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := parseOpenAPISpec(specPath); err == nil {
				t.Fatalf("parser accepted unsupported layout:\n%s", body)
			}
		})
	}
}

// TestOpenAPIParserReadsCommentedMethods proves the comment stripping above the
// method check cannot hide a valid operation either: a trailing comment on a
// method key still parses as that method.
func TestOpenAPIParserReadsCommentedMethods(t *testing.T) {
	body := "paths:\n  /x:\n    get:  # fetch it\n"
	specPath := filepath.Join(t.TempDir(), "openapi.yaml")
	if err := os.WriteFile(specPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	operations, _, err := parseOpenAPISpec(specPath)
	if err != nil {
		t.Fatalf("parser rejected a commented method key: %v", err)
	}
	if _, ok := operations["GET /x"]; !ok {
		t.Fatalf("commented GET /x was not parsed, got %v", operations)
	}
}

// TestOpenAPIParserRejectsHiddenExtraOperation guards the exact case Lens
// found: an OpenAPI-only operation whose method key is indented six spaces used
// to be skipped, so the parity comparison silently shrank. The injected spec is
// the real contract plus one extra method one level too deep.
func TestOpenAPIParserRejectsHiddenExtraOperation(t *testing.T) {
	specPath := filepath.Join(repoRoot(t), "packages", "contracts", "openapi", "openapi.yaml")
	body, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatal(err)
	}
	needle := "\n    get:\n"
	if !bytes.Contains(body, []byte(needle)) {
		t.Fatalf("spec has no %q to extend", needle)
	}
	hidden := strings.Replace(string(body), needle, needle+"      put:  # hidden extra operation\n", 1)
	if hidden == string(body) {
		t.Fatal("injection did not change the spec")
	}
	injected := filepath.Join(t.TempDir(), "openapi.yaml")
	if err := os.WriteFile(injected, []byte(hidden), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := parseOpenAPISpec(injected); err == nil {
		t.Fatal("parser accepted an extra operation whose method key is indented six spaces")
	}
}

// TestOpenAPIParserRejectsQuotedMethodInRealSpec covers the case Lens found at
// head 38e98d9: a quoted method key was skipped, so an OpenAPI-only operation
// could be hidden. The injected spec is the real contract plus one quoted method.
func TestOpenAPIParserRejectsQuotedMethodInRealSpec(t *testing.T) {
	specPath := filepath.Join(repoRoot(t), "packages", "contracts", "openapi", "openapi.yaml")
	body, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatal(err)
	}
	needle := "\n    get:\n"
	if !bytes.Contains(body, []byte(needle)) {
		t.Fatalf("spec has no %q to extend", needle)
	}
	hidden := strings.Replace(string(body), needle, needle+"    \"put\":  # hidden extra operation\n", 1)
	if hidden == string(body) {
		t.Fatal("injection did not change the spec")
	}
	injected := filepath.Join(t.TempDir(), "openapi.yaml")
	if err := os.WriteFile(injected, []byte(hidden), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := parseOpenAPISpec(injected); err == nil {
		t.Fatal("parser accepted an extra operation whose method key is quoted")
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
// already uses instead of pulling in a YAML dependency just for this test, and
// rejects layouts it cannot read reliably.
func parseOpenAPISpec(path string) (map[string]struct{}, []string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()

	operations := make(map[string]struct{})
	declaredComponents := make(map[string]struct{})
	componentRefs := make(map[string]struct{})
	var fileRefs []string
	inPaths, inComponents := false, false
	section, currentPath := "", ""

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "\t") {
			return nil, nil, fmt.Errorf("tab indentation is unsupported: %q", line)
		}
		trimmed := strings.TrimSpace(stripInlineComment(line))
		indent := len(line) - len(strings.TrimLeft(line, " "))

		if index := strings.Index(line, "$ref: "); index >= 0 {
			ref := strings.Trim(strings.TrimSpace(line[index+len("$ref: "):]), `"'`)
			if fields := strings.Fields(ref); len(fields) > 0 {
				ref = strings.Trim(fields[0], `"'`)
			}
			if strings.HasPrefix(ref, "#/components/") {
				componentRefs[strings.TrimPrefix(ref, "#/components/")] = struct{}{}
			} else if ref != "" && !strings.Contains(ref, "://") {
				fileRefs = append(fileRefs, ref)
			}
		}

		if indent == 0 && strings.HasPrefix(trimmed, "paths:") {
			if trimmed != "paths:" {
				return nil, nil, fmt.Errorf("flow-style or inline paths block is unsupported: %q", line)
			}
			inPaths, inComponents = true, false
			continue
		}
		if indent == 0 && trimmed == "components:" {
			inPaths, inComponents = false, true
			continue
		}
		if inPaths && indent == 0 && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			inPaths = false
		}

		if inPaths {
			key := strings.TrimSuffix(trimmed, ":")
			switch {
			case strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "["):
				return nil, nil, fmt.Errorf("flow-style mapping or sequence under paths is unsupported: %q", line)
			case indent <= 4 && (strings.Contains(trimmed, ": {") || strings.Contains(trimmed, ": [")):
				return nil, nil, fmt.Errorf("inline YAML under paths is unsupported: %q", line)
			case indent <= 4 && (strings.HasPrefix(trimmed, "&") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "<<")):
				return nil, nil, fmt.Errorf("anchors, aliases, and merge keys under paths are unsupported: %q", line)
			case indent == 4 && strings.HasPrefix(trimmed, "$ref:"):
				return nil, nil, fmt.Errorf("path-item $ref is unsupported: %q", line)
			case strings.HasPrefix(trimmed, "/") && strings.HasSuffix(trimmed, ":"):
				if indent != 2 {
					return nil, nil, fmt.Errorf("path key indentation must be 2 spaces: %q", line)
				}
				currentPath = key
			case indent == 2 && strings.HasPrefix(trimmed, "/"):
				return nil, nil, fmt.Errorf("path key must be a simple block key ending in ':': %q", line)
			case indent == 2 && strings.HasSuffix(trimmed, ":"):
				return nil, nil, fmt.Errorf("unsupported path key: %q", line)
			case indent == 4 && methodKey(trimmed) != "" && methodKey(trimmed) != key:
				return nil, nil, fmt.Errorf("quoted method key is unsupported: %q", line)
			case indent == 4 && isHTTPMethod(key):
				operations[strings.ToUpper(key)+" "+currentPath] = struct{}{}
			case methodKey(trimmed) != "":
				return nil, nil, fmt.Errorf("method key indentation must be 4 spaces: %q", line)
			}
			continue
		}

		if inComponents {
			switch {
			case indent == 2 && strings.HasSuffix(trimmed, ":"):
				section = strings.TrimSuffix(trimmed, ":")
			case indent == 4 && strings.HasSuffix(trimmed, ":"):
				declaredComponents[section+"/"+strings.TrimSuffix(trimmed, ":")] = struct{}{}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, err
	}
	if len(operations) == 0 {
		return nil, nil, fmt.Errorf("no operations parsed from OpenAPI spec")
	}
	for ref := range componentRefs {
		if _, ok := declaredComponents[ref]; !ok {
			return nil, nil, fmt.Errorf("OpenAPI references undefined component %s", ref)
		}
	}
	return operations, fileRefs, nil
}

// yamlKey returns a YAML line's block key, ignoring any inline value, so a
// method written with a value or comment is still recognised as a method.
func yamlKey(trimmed string) string {
	if index := strings.Index(trimmed, ":"); index >= 0 {
		return strings.TrimSpace(trimmed[:index])
	}
	return ""
}

// methodKey returns the HTTP method named by a YAML key, quoted or not, so a
// quoted key cannot hide an operation from the parity comparison.
func methodKey(trimmed string) string {
	name := yamlKey(trimmed)
	if len(name) > 1 && (name[0] == '"' || name[0] == '\'') && name[len(name)-1] == name[0] {
		name = name[1 : len(name)-1]
	}
	if isHTTPMethod(name) {
		return name
	}
	return ""
}

// stripInlineComment removes a trailing YAML comment so a comment cannot hide a
// structural key from the checks in parseOpenAPISpec. A '#' that follows a
// quote, as in a "#/components/..." reference, is left alone.
func stripInlineComment(line string) string {
	for index := 1; index < len(line); index++ {
		if line[index] == '#' && (line[index-1] == ' ' || line[index-1] == '\t') {
			return line[:index]
		}
	}
	return line
}

func isHTTPMethod(value string) bool {
	switch value {
	case "get", "post", "put", "patch", "delete", "head", "options", "trace":
		return true
	default:
		return false
	}
}
