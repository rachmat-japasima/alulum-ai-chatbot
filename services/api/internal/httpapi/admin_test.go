package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	conversationapp "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
)

type adminHTTPStore struct {
	conversationapp.Store
	conversationapp.AdminStore
	handling       conversationapp.ConversationHandling
	reply          conversationapp.AdminMessage
	unit           conversationapp.ConversationUnitAssignment
	assignees      []conversationapp.UserRef
	assigneesScope *uuid.UUID
	err            error
	mutated        bool
}

func (s *adminHTTPStore) ListAdminConversations(context.Context, access.Principal, conversationapp.AdminListParams, int, int) ([]conversationapp.AdminConversationSummary, int64, error) {
	if s.err != nil {
		return nil, 0, s.err
	}
	return []conversationapp.AdminConversationSummary{}, 0, nil
}

func (s *adminHTTPStore) GetAdminConversation(context.Context, access.Principal, uuid.UUID) (conversationapp.AdminConversationDetail, error) {
	if s.err != nil {
		return conversationapp.AdminConversationDetail{}, s.err
	}
	return conversationapp.AdminConversationDetail{}, nil
}

func (s *adminHTTPStore) ListAdminAssignees(_ context.Context, _ access.Principal, conversationID *uuid.UUID) ([]conversationapp.UserRef, error) {
	s.assigneesScope = conversationID
	if s.err != nil {
		return nil, s.err
	}
	if s.assignees != nil {
		return s.assignees, nil
	}
	return []conversationapp.UserRef{}, nil
}

func (s *adminHTTPStore) ListAdminMessages(context.Context, access.Principal, uuid.UUID, int, int) ([]conversationapp.AdminMessage, int64, error) {
	if s.err != nil {
		return nil, 0, s.err
	}
	return []conversationapp.AdminMessage{}, 0, nil
}

func (s *adminHTTPStore) TakeoverConversation(context.Context, access.Principal, conversationapp.HandlingMutationParams, *audit.Service) (conversationapp.ConversationHandling, error) {
	s.mutated = true
	return s.handling, s.err
}

func (s *adminHTTPStore) ReassignConversation(context.Context, access.Principal, conversationapp.HandlingMutationParams, *audit.Service) (conversationapp.ConversationHandling, error) {
	s.mutated = true
	return s.handling, s.err
}

func (s *adminHTTPStore) ReturnConversationToAI(context.Context, access.Principal, conversationapp.HandlingMutationParams, *audit.Service) (conversationapp.ConversationHandling, error) {
	s.mutated = true
	return s.handling, s.err
}

func (s *adminHTTPStore) AssignConversationUnit(context.Context, access.Principal, conversationapp.AssignUnitParams, *audit.Service) (conversationapp.ConversationUnitAssignment, error) {
	s.mutated = true
	return s.unit, s.err
}

func (s *adminHTTPStore) StaffReplyConversation(context.Context, access.Principal, conversationapp.StaffReplyParams, *audit.Service) (conversationapp.AdminMessage, error) {
	s.mutated = true
	return s.reply, s.err
}

func adminHTTPPrincipal(scope access.Scope, permissions ...string) access.Principal {
	return access.Principal{
		UserID:         uuid.New(),
		OrganizationID: uuid.New(),
		Assignments:    []access.Assignment{{RoleKey: "administrator", Scope: scope, Permissions: permissions}},
	}
}

const allAdminPermissions = "conversations.admin_read conversations.takeover conversations.reassign conversations.return_to_ai conversations.assign_unit conversations.admin_reply monitoring.read audit.read"

func adminTestRouter(principal access.Principal, store conversationapp.Store) http.Handler {
	service := conversationapp.NewService(store, nil, time.Second)
	return NewRouter(Dependencies{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Environment:   "test",
		Authenticator: staticAuthenticator{principal: principal},
		Conversations: service,
	})
}

func adminRequest(router http.Handler, method, path, body, key string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, path, reader)
	request.Header.Set("Authorization", "Bearer test")
	request.Header.Set("Content-Type", "application/json")
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func adminErrorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error body %q: %v", recorder.Body.String(), err)
	}
	return envelope.Error.Code
}

func TestAdminConversationHTTPValidationAndErrors(t *testing.T) {
	principal := adminHTTPPrincipal(access.Scope{Type: access.ScopeAllUnits}, strings.Fields(allAdminPermissions)...)
	store := &adminHTTPStore{}
	router := adminTestRouter(principal, store)
	conversationID := uuid.New().String()

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		key    string
		status int
		code   string
	}{
		{"list", http.MethodGet, "/api/v1/admin/conversations", "", "", http.StatusOK, ""},
		{"list bad pagination", http.MethodGet, "/api/v1/admin/conversations?limit=0", "", "", http.StatusBadRequest, "INVALID_PAGINATION"},
		{"list bad mode", http.MethodGet, "/api/v1/admin/conversations?mode=x", "", "", http.StatusBadRequest, "INVALID_REQUEST"},
		{"list bad unit", http.MethodGet, "/api/v1/admin/conversations?unit=x", "", "", http.StatusBadRequest, "INVALID_ID"},
		{"list bad assignee", http.MethodGet, "/api/v1/admin/conversations?assignee=x", "", "", http.StatusBadRequest, "INVALID_ID"},
		{"detail bad id", http.MethodGet, "/api/v1/admin/conversations/nope", "", "", http.StatusBadRequest, "INVALID_ID"},
		{"assignees", http.MethodGet, "/api/v1/admin/conversations/assignees", "", "", http.StatusOK, ""},
		{"assignees bad conversation", http.MethodGet, "/api/v1/admin/conversations/assignees?conversation=nope", "", "", http.StatusBadRequest, "INVALID_ID"},
		{"detail", http.MethodGet, "/api/v1/admin/conversations/" + conversationID, "", "", http.StatusOK, ""},
		{"messages", http.MethodGet, "/api/v1/admin/conversations/" + conversationID + "/messages", "", "", http.StatusOK, ""},
		{"reply missing key", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/messages", `{"message":"Halo"}`, "", http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY"},
		{"reply empty", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/messages", `{"message":" "}`, "key-1", http.StatusBadRequest, "INVALID_REQUEST"},
		{"reply unknown field", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/messages", `{"message":"Halo","x":1}`, "key-1", http.StatusBadRequest, "INVALID_REQUEST"},
		{"reply", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/messages", `{"message":"Halo"}`, "key-1", http.StatusCreated, ""},
		{"takeover missing key", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/takeover", `{"expected_handling_revision":1}`, "", http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY"},
		{"takeover missing revision", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/takeover", `{}`, "key-1", http.StatusBadRequest, "INVALID_REQUEST"},
		{"takeover bad assignee", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/takeover", `{"expected_handling_revision":1,"assignee_user_id":"x"}`, "key-1", http.StatusBadRequest, "INVALID_ID"},
		{"takeover null assignee", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/takeover", `{"expected_handling_revision":1,"assignee_user_id":null}`, "key-1", http.StatusBadRequest, "INVALID_ID"},
		{"takeover", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/takeover", `{"expected_handling_revision":1}`, "key-1", http.StatusOK, ""},
		{"reassign bad assignee", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/reassign", `{"expected_handling_revision":1,"assignee_user_id":"x"}`, "key-1", http.StatusBadRequest, "INVALID_ID"},
		{"reassign", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/reassign", `{"expected_handling_revision":1,"assignee_user_id":"` + uuid.NewString() + `"}`, "key-1", http.StatusConflict, "HANDLING_CONFLICT"},
		{"return bad revision", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/return-to-ai", `{"expected_handling_revision":0}`, "key-1", http.StatusBadRequest, "INVALID_REQUEST"},
		{"return", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/return-to-ai", `{"expected_handling_revision":1}`, "key-1", http.StatusOK, ""},
		{"assign unit bad uuid", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/unit", `{"expected_handling_revision":1,"education_unit_id":"x"}`, "key-1", http.StatusBadRequest, "INVALID_EDUCATION_UNIT"},
		{"assign unit", http.MethodPost, "/api/v1/admin/conversations/" + conversationID + "/unit", `{"expected_handling_revision":1,"education_unit_id":"` + uuid.NewString() + `"}`, "key-1", http.StatusOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store.err = nil
			if tc.code == "HANDLING_CONFLICT" {
				store.err = &conversationapp.HandlingConflictError{Expected: 1, Current: 2, Mode: "ai"}
			}
			recorder := adminRequest(router, tc.method, tc.path, tc.body, tc.key)
			if recorder.Code != tc.status {
				t.Fatalf("status = %d, want %d, body=%s", recorder.Code, tc.status, recorder.Body.String())
			}
			if tc.code != "" && adminErrorCode(t, recorder) != tc.code {
				t.Fatalf("error code = %s, want %s, body=%s", adminErrorCode(t, recorder), tc.code, recorder.Body.String())
			}
		})
	}
}

func TestAdminConversationHTTPReplayHeadersAndForbidden(t *testing.T) {
	conversationID := uuid.NewString()
	unitID := uuid.New()

	store := &adminHTTPStore{
		handling: conversationapp.ConversationHandling{ConversationID: uuid.New(), HandlingMode: "human", HandlingRevision: 2, Replayed: true},
		reply:    conversationapp.AdminMessage{ID: uuid.New(), ConversationID: uuid.New(), Replayed: true},
		unit:     conversationapp.ConversationUnitAssignment{ConversationID: uuid.New(), EducationUnitID: unitID, UnitState: "resolved", HandlingRevision: 2, Replayed: true},
	}
	principal := adminHTTPPrincipal(access.Scope{Type: access.ScopeAllUnits}, strings.Fields(allAdminPermissions)...)
	router := adminTestRouter(principal, store)

	for _, tc := range []struct {
		path string
		body string
		want int
	}{
		{"/api/v1/admin/conversations/" + conversationID + "/takeover", `{"expected_handling_revision":1}`, http.StatusOK},
		{"/api/v1/admin/conversations/" + conversationID + "/reassign", `{"expected_handling_revision":1,"assignee_user_id":"` + uuid.NewString() + `"}`, http.StatusOK},
		{"/api/v1/admin/conversations/" + conversationID + "/return-to-ai", `{"expected_handling_revision":1}`, http.StatusOK},
		{"/api/v1/admin/conversations/" + conversationID + "/unit", `{"expected_handling_revision":1,"education_unit_id":"` + unitID.String() + `"}`, http.StatusOK},
	} {
		recorder := adminRequest(router, http.MethodPost, tc.path, tc.body, "replay-key")
		if recorder.Code != tc.want || recorder.Header().Get("X-Idempotency-Replay") != "true" {
			t.Fatalf("%s: status=%d replay=%q body=%s", tc.path, recorder.Code, recorder.Header().Get("X-Idempotency-Replay"), recorder.Body.String())
		}
	}
	recorder := adminRequest(router, http.MethodPost, "/api/v1/admin/conversations/"+conversationID+"/messages", `{"message":"Halo"}`, "replay-key")
	if recorder.Code != http.StatusCreated || recorder.Header().Get("X-Idempotency-Replay") != "true" {
		t.Fatalf("reply replay: status=%d replay=%q body=%s", recorder.Code, recorder.Header().Get("X-Idempotency-Replay"), recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "replayed") {
		t.Fatalf("replayed flag must not be serialized: %s", recorder.Body.String())
	}

	store.err = conversationapp.ErrNotFound
	recorder = adminRequest(router, http.MethodGet, "/api/v1/admin/conversations/"+conversationID, "", "")
	if recorder.Code != http.StatusNotFound || adminErrorCode(t, recorder) != "CONVERSATION_NOT_FOUND" {
		t.Fatalf("not found: %d %s", recorder.Code, recorder.Body.String())
	}

	denied := adminTestRouter(access.Principal{UserID: uuid.New()}, store)
	recorder = adminRequest(denied, http.MethodGet, "/api/v1/admin/conversations", "", "")
	if recorder.Code != http.StatusForbidden || adminErrorCode(t, recorder) != "FORBIDDEN" {
		t.Fatalf("forbidden: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminSupportEndpointsAuthValidationAndUnavailable(t *testing.T) {
	router := NewRouter(Dependencies{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Environment:   "test",
		Authenticator: staticAuthenticator{principal: adminHTTPPrincipal(access.Scope{Type: access.ScopeSystem}, strings.Fields(allAdminPermissions)...)},
	})

	cases := []struct {
		method string
		path   string
		status int
		code   string
	}{
		{http.MethodGet, "/api/v1/admin/users", http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE"},
		{http.MethodGet, "/api/v1/admin/users/" + uuid.NewString(), http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE"},
		{http.MethodGet, "/api/v1/admin/access-catalog", http.StatusServiceUnavailable, "STAFF_ADMIN_UNAVAILABLE"},
		{http.MethodGet, "/api/v1/admin/audit-events?limit=0", http.StatusBadRequest, "INVALID_PAGINATION"},
		{http.MethodGet, "/api/v1/admin/audit-events?outcome=x", http.StatusBadRequest, "INVALID_REQUEST"},
		{http.MethodGet, "/api/v1/admin/audit-events?from=2026-01-02T00:00:00Z&to=2026-01-01T00:00:00Z", http.StatusBadRequest, "INVALID_TIME_RANGE"},
		{http.MethodGet, "/api/v1/admin/audit-events?from=2026-01-01T00:00:00Z&to=2026-01-01T00:00:00Z", http.StatusBadRequest, "INVALID_TIME_RANGE"},
		{http.MethodGet, "/api/v1/admin/audit-events?from=bad", http.StatusBadRequest, "INVALID_REQUEST"},
		{http.MethodGet, "/api/v1/admin/audit-events?unit=bad", http.StatusBadRequest, "INVALID_ID"},
		{http.MethodGet, "/api/v1/admin/audit-events", http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE"},
		{http.MethodGet, "/api/v1/admin/monitoring/snapshot", http.StatusServiceUnavailable, "MONITORING_UNAVAILABLE"},
	}
	for _, tc := range cases {
		recorder := adminRequest(router, tc.method, tc.path, "", "")
		if recorder.Code != tc.status || adminErrorCode(t, recorder) != tc.code {
			t.Fatalf("%s %s: status=%d body=%s, want %d %s", tc.method, tc.path, recorder.Code, recorder.Body.String(), tc.status, tc.code)
		}
	}

	// Audit reads are denied without audit.read before any validation.
	noAudit := NewRouter(Dependencies{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Environment:   "test",
		Authenticator: staticAuthenticator{principal: access.Principal{UserID: uuid.New()}},
	})
	recorder := adminRequest(noAudit, http.MethodGet, "/api/v1/admin/audit-events", "", "")
	if recorder.Code != http.StatusForbidden || adminErrorCode(t, recorder) != "FORBIDDEN" {
		t.Fatalf("audit without permission: %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = adminRequest(noAudit, http.MethodGet, "/api/v1/admin/monitoring/snapshot", "", "")
	if recorder.Code != http.StatusForbidden || adminErrorCode(t, recorder) != "FORBIDDEN" {
		t.Fatalf("monitoring without permission: %d %s", recorder.Code, recorder.Body.String())
	}

	// Unit-scoped audit readers may not query a unit outside their scope.
	unitA, unitB := uuid.New(), uuid.New()
	scoped := adminHTTPPrincipal(access.Scope{Type: access.ScopeSelectedUnits, EducationUnitIDs: []uuid.UUID{unitA}}, "audit.read")
	scopedRouter := NewRouter(Dependencies{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Environment:   "test",
		Authenticator: staticAuthenticator{principal: scoped},
	})
	recorder = adminRequest(scopedRouter, http.MethodGet, "/api/v1/admin/audit-events?unit="+unitB.String(), "", "")
	if recorder.Code != http.StatusForbidden || adminErrorCode(t, recorder) != "SCOPE_FORBIDDEN" {
		t.Fatalf("out-of-scope audit unit: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminAssigneesHTTPResponseShapeAndErrors(t *testing.T) {
	principal := adminHTTPPrincipal(access.Scope{Type: access.ScopeAllUnits}, strings.Fields(allAdminPermissions)...)
	staffID := uuid.New()
	store := &adminHTTPStore{assignees: []conversationapp.UserRef{{ID: staffID, DisplayName: "Staff One"}}}
	router := adminTestRouter(principal, store)
	conversationID := uuid.NewString()

	recorder := adminRequest(router, http.MethodGet, "/api/v1/admin/conversations/assignees?conversation="+conversationID, "", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if store.assigneesScope == nil || store.assigneesScope.String() != conversationID {
		t.Fatalf("conversation scope = %v, want %s", store.assigneesScope, conversationID)
	}
	var body struct {
		Data []map[string]any `json:"data"`
		Meta map[string]any   `json:"meta"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 || body.Data[0]["id"] != staffID.String() || body.Data[0]["display_name"] != "Staff One" || len(body.Data[0]) != 2 {
		t.Fatalf("assignees data=%v", body.Data)
	}
	if body.Meta == nil {
		t.Fatalf("assignees meta missing: %s", recorder.Body.String())
	}

	// Without ?conversation the store receives nil and lists caller-scope options.
	recorder = adminRequest(router, http.MethodGet, "/api/v1/admin/conversations/assignees", "", "")
	if recorder.Code != http.StatusOK || store.assigneesScope != nil {
		t.Fatalf("unscoped assignees: status=%d scope=%v body=%s", recorder.Code, store.assigneesScope, recorder.Body.String())
	}

	store.err = conversationapp.ErrNotFound
	recorder = adminRequest(router, http.MethodGet, "/api/v1/admin/conversations/assignees?conversation="+conversationID, "", "")
	if recorder.Code != http.StatusNotFound || adminErrorCode(t, recorder) != "CONVERSATION_NOT_FOUND" {
		t.Fatalf("assignees not found: %d %s", recorder.Code, recorder.Body.String())
	}
	store.err = conversationapp.ErrForbidden
	recorder = adminRequest(router, http.MethodGet, "/api/v1/admin/conversations/assignees", "", "")
	if recorder.Code != http.StatusForbidden || adminErrorCode(t, recorder) != "FORBIDDEN" {
		t.Fatalf("assignees forbidden: %d %s", recorder.Code, recorder.Body.String())
	}
	store.err = conversationapp.ErrAdminUnavailable
	recorder = adminRequest(router, http.MethodGet, "/api/v1/admin/conversations/assignees", "", "")
	if recorder.Code != http.StatusServiceUnavailable || adminErrorCode(t, recorder) != "CONVERSATIONS_UNAVAILABLE" {
		t.Fatalf("assignees unavailable: %d %s", recorder.Code, recorder.Body.String())
	}
	store.err = nil
	recorder = adminRequest(router, http.MethodPost, "/api/v1/admin/conversations/assignees", "", "")
	if recorder.Code != http.StatusMethodNotAllowed || adminErrorCode(t, recorder) != "METHOD_NOT_ALLOWED" {
		t.Fatalf("assignees method: %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = adminRequest(adminTestRouter(access.Principal{UserID: uuid.New()}, store), http.MethodGet, "/api/v1/admin/conversations/assignees", "", "")
	if recorder.Code != http.StatusForbidden || adminErrorCode(t, recorder) != "FORBIDDEN" {
		t.Fatalf("assignees without admin_read: %d %s", recorder.Code, recorder.Body.String())
	}
}
