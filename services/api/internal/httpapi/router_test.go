package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/auth"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
)

type pingCheckerFunc func(context.Context) error

func (f pingCheckerFunc) Ping(ctx context.Context) error { return f(ctx) }

type schemaCheckerFunc func(context.Context) error

func (f schemaCheckerFunc) Check(ctx context.Context) error { return f(ctx) }

type failingAuthenticator struct {
	err error
}

func (a failingAuthenticator) Authenticate(context.Context, string) (access.Principal, error) {
	return access.Principal{}, a.err
}

func TestHealthAndAuthenticationEnvelopes(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(Dependencies{Logger: logger, Environment: "test"})

	live := httptest.NewRecorder()
	router.ServeHTTP(live, httptest.NewRequest(http.MethodGet, "/health/live", nil))
	if live.Code != http.StatusOK {
		t.Fatalf("liveness status = %d", live.Code)
	}

	ready := httptest.NewRecorder()
	router.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if ready.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable readiness status = %d", ready.Code)
	}

	protected := httptest.NewRecorder()
	router.ServeHTTP(protected, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil))
	if protected.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured authentication status = %d", protected.Code)
	}
	var response struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.NewDecoder(protected.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Error.Code != "AUTH_UNAVAILABLE" || response.Error.RequestID == "" {
		t.Fatalf("unexpected error envelope: %+v", response)
	}
}

func TestUnknownRouteAndWrongMethodUseDocumentedEnvelopes(t *testing.T) {
	router := NewRouter(Dependencies{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Environment: "test"})

	for _, testCase := range []struct {
		name   string
		method string
		path   string
		status int
		code   string
	}{
		{name: "unknown path", method: http.MethodGet, path: "/health/missing", status: http.StatusNotFound, code: "NOT_FOUND"},
		{name: "wrong method", method: http.MethodPost, path: "/health/live", status: http.StatusMethodNotAllowed, code: "METHOD_NOT_ALLOWED"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(testCase.method, testCase.path, nil))
			if recorder.Code != testCase.status {
				t.Fatalf("status = %d, want %d", recorder.Code, testCase.status)
			}
			var response struct {
				Error struct {
					Code      string `json:"code"`
					Message   string `json:"message"`
					RequestID string `json:"request_id"`
				} `json:"error"`
			}
			if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
				t.Fatal(err)
			}
			if response.Error.Code != testCase.code || response.Error.Message == "" || response.Error.RequestID == "" {
				t.Fatalf("unexpected error envelope: %+v", response)
			}
		})
	}
}

func TestAuthenticationErrorClassification(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, testCase := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{name: "invalid token", err: auth.ErrB0InvalidToken, status: http.StatusUnauthorized, code: "UNAUTHENTICATED"},
		{name: "unknown key", err: auth.ErrB0UnknownKey, status: http.StatusUnauthorized, code: "UNAUTHENTICATED"},
		{name: "mfa required", err: auth.ErrMFARequired, status: http.StatusForbidden, code: "MFA_REQUIRED"},
		{name: "onboarding required", err: auth.ErrOnboardingRequired, status: http.StatusForbidden, code: "ONBOARDING_REQUIRED"},
		{name: "identity missing", err: auth.ErrB0IdentityMissing, status: http.StatusForbidden, code: "FORBIDDEN"},
		{name: "identity inactive", err: auth.ErrB0IdentityInactive, status: http.StatusForbidden, code: "FORBIDDEN"},
		{name: "dependency failed", err: errors.New("jwks unavailable"), status: http.StatusServiceUnavailable, code: "AUTH_UNAVAILABLE"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			router := NewRouter(Dependencies{
				Logger: logger, Environment: "test",
				Authenticator: failingAuthenticator{err: testCase.err},
			})
			request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			request.Header.Set("Authorization", "Bearer test-token")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			if recorder.Code != testCase.status || !strings.Contains(recorder.Body.String(), `"code":"`+testCase.code+`"`) {
				t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestReadinessReportsDrainingBeforeProcessStop(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := NewRouter(Dependencies{
		Logger: logger, Environment: "test",
		Database: pingCheckerFunc(func(context.Context) error { return nil }),
		Schema:   schemaCheckerFunc(func(context.Context) error { return nil }),
		Draining: func() bool { return true },
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"status":"draining"`) {
		t.Fatalf("unexpected draining readiness response: %d %s", recorder.Code, recorder.Body.String())
	}
}

type readyObjectStore struct {
	checkErr *error
}

func (s readyObjectStore) Put(context.Context, string, io.Reader, int64, string) error { return nil }

func (s readyObjectStore) Open(context.Context, string) (io.ReadCloser, int64, error) {
	return io.NopCloser(strings.NewReader("")), 0, nil
}

func (s readyObjectStore) Stat(context.Context, string) (knowledge.ObjectStat, error) {
	return knowledge.ObjectStat{}, nil
}

func (s readyObjectStore) Check(context.Context) error { return *s.checkErr }

func TestReadinessChecksObjectStorage(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	checkErr := errors.New("storage unavailable")
	router := NewRouter(Dependencies{
		Logger:      logger,
		Environment: "test",
		Database:    pingCheckerFunc(func(context.Context) error { return nil }),
		Schema:      schemaCheckerFunc(func(context.Context) error { return nil }),
		ObjectStore: readyObjectStore{checkErr: &checkErr},
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"status":"not_ready"`) {
		t.Fatalf("unexpected storage-failure readiness response: %d %s", recorder.Code, recorder.Body.String())
	}
	checkErr = nil
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("ready status = %d", recorder.Code)
	}
}

func TestSchemaFailureKeepsLivenessAndCanRecoverReadiness(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ready := false
	router := NewRouter(Dependencies{
		Logger:      logger,
		Environment: "test",
		Database: pingCheckerFunc(func(context.Context) error {
			return nil
		}),
		Schema: schemaCheckerFunc(func(context.Context) error {
			if !ready {
				return errors.New("schema mismatch")
			}
			return nil
		}),
	})

	assertStatus := func(path string, want int) {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != want {
			t.Fatalf("%s status = %d, want %d", path, recorder.Code, want)
		}
	}
	assertStatus("/health/live", http.StatusOK)
	assertStatus("/health/ready", http.StatusServiceUnavailable)

	ready = true
	assertStatus("/health/live", http.StatusOK)
	assertStatus("/health/ready", http.StatusOK)
}
