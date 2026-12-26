package auth

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuthLogsOmitRawSessionID(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		if bytes.Contains(source, []byte(`"session_id"`)) {
			t.Fatalf("%s references raw session log field session_id", name)
		}
	}
	if checked == 0 {
		t.Fatal("no auth sources checked")
	}

	authenticator, err := os.ReadFile("jwt_authenticator.go")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(authenticator, []byte("identity.SessionID")) || bytes.Contains(authenticator, []byte("SessionID")) {
		t.Fatal("JWT authenticator must not pass verified session identity into logs")
	}
	for _, required := range []string{"authentication_denied", "authentication_succeeded", `"auth_subject"`, `"security_event"`} {
		if !bytes.Contains(authenticator, []byte(required)) {
			t.Fatalf("auth audit log field %s was accidentally removed", required)
		}
	}
}
