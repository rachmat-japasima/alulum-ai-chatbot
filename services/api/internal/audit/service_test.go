package audit

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactMetadataRemovesSensitiveValues(t *testing.T) {
	redacted := redactMetadata(map[string]any{
		"operation": "recovery",
		"password":  "never-log-this",
		"nested": map[string]any{
			"authorization": "Bearer secret",
			"safe":          "retained",
		},
		"backupCodes": []any{"one", "two"},
	}, 0)
	serialized := strings.ToLower(redactString(redacted))
	for _, forbidden := range []string{"never-log-this", "bearer secret", "backupcodes"} {
		if strings.Contains(serialized, forbidden) {
			t.Fatalf("redacted metadata contains %q: %s", forbidden, serialized)
		}
	}
	if !strings.Contains(serialized, "retained") {
		t.Fatalf("safe metadata was removed: %s", serialized)
	}
}

func redactString(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
