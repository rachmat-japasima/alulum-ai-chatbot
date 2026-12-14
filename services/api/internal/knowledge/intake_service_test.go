package knowledge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

type previewRepository struct {
	IntakeRepository
	scope VersionScope
}

func (r *previewRepository) LoadVersionScope(context.Context, uuid.UUID, uuid.UUID) (VersionScope, error) {
	return r.scope, nil
}

func TestExtractionPreviewUsesUnicodeCodePoints(t *testing.T) {
	documentID, versionID, unitID := uuid.New(), uuid.New(), uuid.New()
	text := "A😀e\u0301قZ"
	repo := &previewRepository{scope: VersionScope{
		DocumentScope: DocumentScope{DocumentID: documentID, UnitID: unitID},
		VersionID:     versionID, VersionRevision: 7, Extraction: &text, ContentSHA256: sha256Hex([]byte(text)),
	}}
	service := NewIntakeService(repo, nil, DefaultIntakePolicy())
	actor := access.Principal{UserID: uuid.New(), Assignments: []access.Assignment{{Scope: access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}}, Permissions: []string{PermissionRead}}}}
	var rebuilt strings.Builder
	offset := 0
	for {
		preview, err := service.ExtractionPreview(context.Background(), ExtractionPreviewInput{Actor: actor, DocumentID: documentID, VersionID: versionID, Offset: offset, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		if preview.TotalChars != len([]rune(text)) {
			t.Fatalf("total chars = %d", preview.TotalChars)
		}
		rebuilt.WriteString(preview.Text)
		if !preview.HasMore {
			if preview.NextOffset != nil {
				t.Fatal("next offset should be null at end")
			}
			break
		}
		offset = *preview.NextOffset
	}
	if rebuilt.String() != text {
		t.Fatalf("windows = %q, want %q", rebuilt.String(), text)
	}
	preview, err := service.ExtractionPreview(context.Background(), ExtractionPreviewInput{Actor: actor, DocumentID: documentID, VersionID: versionID, Offset: len([]rune(text)), Limit: 2})
	if err != nil || preview.Text != "" || preview.HasMore {
		t.Fatalf("offset==total preview = %+v err=%v", preview, err)
	}
	_, err = service.ExtractionPreview(context.Background(), ExtractionPreviewInput{Actor: actor, DocumentID: documentID, VersionID: versionID, Offset: len([]rune(text)) + 1, Limit: 2})
	assertDomainCode(t, err, "INVALID_EXTRACTION_WINDOW")
}

func TestFingerprintExcludesUploadAttemptAndCoversFileIdentity(t *testing.T) {
	metadata := []byte(`{"title":"Rules","education_unit_id":"one"}`)
	fileHash := strings.Repeat("a", 64)
	first := intakeFingerprint(OperationCreateDocument, "/api/v1/knowledge/documents", metadata, fileHash)
	second := intakeFingerprint(OperationCreateDocument, "/api/v1/knowledge/documents", metadata, fileHash)
	if first != second || len(first) != 64 {
		t.Fatalf("fingerprints are not stable: %s %s", first, second)
	}
	if first == intakeFingerprint(OperationCreateDocument, "/api/v1/knowledge/documents", metadata, strings.Repeat("b", 64)) {
		t.Fatal("file hash did not affect the request fingerprint")
	}
	if first == intakeFingerprint(OperationCreateVersion, "/api/v1/knowledge/documents/one/versions", metadata, fileHash) {
		t.Fatal("operation or canonical path did not affect the request fingerprint")
	}
}

func TestDomainValidationAndStableErrors(t *testing.T) {
	if err := validateReason("no"); err == nil {
		t.Fatal("short reason accepted")
	} else {
		assertDomainCode(t, err, "INVALID_REASON")
	}
	if err := validateReason("valid reason"); err != nil {
		t.Fatal(err)
	}
	from, until := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := validateValidity(&from, &until); err == nil {
		t.Fatal("invalid validity window accepted")
	} else {
		assertDomainCode(t, err, "INVALID_VALIDITY_WINDOW")
	}
	if validExtractor("manual-v1") != true || validExtractor("parser-v9") != false {
		t.Fatal("extractor validation mismatch")
	}
	if validFailureCode(FailureExtractCorrupt) != true || validFailureCode("RAW_ERROR") != false {
		t.Fatal("failure validation mismatch")
	}
	if err := domainErrorFrom(&KnowledgeError{Code: CodeUnsupportedFileType, message: "safe"}); err == nil {
		assertDomainCode(t, err, string(CodeUnsupportedFileType))
	}
	actor := access.Principal{UserID: uuid.New(), Assignments: []access.Assignment{{Scope: access.Scope{Type: access.ScopeAllUnits}, Permissions: []string{PermissionRead}}}}
	service := NewIntakeService(nil, nil, DefaultIntakePolicy())
	if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{Actor: actor, LatestStatuses: []string{"draft"}, Limit: 1}); err == nil {
		t.Fatal("document status accepted as a latest-version filter")
	} else {
		assertDomainCode(t, err, "INVALID_STATUS")
	}
}

func TestListDocumentFiltersValidateBeforeStore(t *testing.T) {
	unitA, unitB := uuid.New(), uuid.New()
	actor := access.Principal{UserID: uuid.New(), Assignments: []access.Assignment{{
		Scope: access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitA}}, Permissions: []string{PermissionRead},
	}}}
	store := &listDocumentsStub{unitIDs: []uuid.UUID{unitA}}
	service := NewIntakeService(store, nil, DefaultIntakePolicy())

	if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{Actor: actor, Category: strings.Repeat("😀", 101), Limit: 1}); err == nil {
		t.Fatal("101-rune category was accepted")
	} else {
		assertDomainCode(t, err, "INVALID_REQUEST")
	}
	if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{Actor: actor, Category: strings.Repeat("😀", 100), Limit: 1}); err != nil {
		t.Fatalf("100-rune category was rejected: %v", err)
	}
	if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{Actor: actor, EducationUnitID: &unitB, Limit: 1}); err == nil {
		t.Fatal("out-of-scope unit filter was accepted")
	} else {
		assertDomainCode(t, err, "SCOPE_FORBIDDEN")
	}
	if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{Actor: actor, EducationUnitID: &unitA, Limit: 1}); err != nil {
		t.Fatalf("authorized unit filter was rejected: %v", err)
	}
	if !store.sawExplicitUnit || len(store.unitIDs) != 1 || store.unitIDs[0] != unitA || store.all {
		t.Fatalf("explicit unit filter did not intersect scope: all=%t units=%v", store.all, store.unitIDs)
	}
	for _, decision := range []string{"approved", "changes_requested", "rejected"} {
		if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{Actor: actor, LatestReviewDecision: decision, Limit: 1}); err != nil {
			t.Fatalf("decision %q was rejected: %v", decision, err)
		}
		if store.lastInput.LatestReviewDecision != decision {
			t.Fatalf("decision %q not passed to store: %#v", decision, store.lastInput.LatestReviewDecision)
		}
	}
	if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{Actor: actor, LatestReviewDecision: "Approved", Limit: 1}); err == nil {
		t.Fatal("invalid decision filter was accepted")
	} else {
		assertDomainCode(t, err, "INVALID_DECISION")
		var domain *DomainError
		if !errors.As(err, &domain) || domain.Details["parameter"] != "latest_review_decision" {
			t.Fatalf("decision error details = %#v", domain)
		}
		allowed, ok := domain.Details["allowed"].([]string)
		if !ok || len(allowed) != 3 || allowed[0] != "approved" || allowed[1] != "changes_requested" || allowed[2] != "rejected" {
			t.Fatalf("decision error allowed = %#v", domain.Details["allowed"])
		}
	}
	if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{Actor: actor, LatestReviewDecision: "changes_requested", EducationUnitID: &unitB, Limit: 1}); err == nil {
		t.Fatal("out-of-scope unit filter with decision was accepted")
	} else {
		assertDomainCode(t, err, "SCOPE_FORBIDDEN")
	}
	if _, err := service.ListDocuments(context.Background(), ListDocumentsInput{LatestReviewDecision: "changes_requested", Limit: 1}); err == nil {
		t.Fatal("unauthenticated decision filter was accepted")
	} else {
		assertDomainCode(t, err, "UNAUTHENTICATED")
	}
}

type listDocumentsStub struct {
	IntakeRepository
	all             bool
	unitIDs         []uuid.UUID
	sawExplicitUnit bool
	lastInput       ListDocumentsInput
}

func (s *listDocumentsStub) ListDocuments(_ context.Context, input ListDocumentsInput, all bool, unitIDs []uuid.UUID) ([]DocumentSummary, int64, error) {
	s.all, s.unitIDs = all, unitIDs
	s.sawExplicitUnit = input.EducationUnitID != nil
	s.lastInput = input
	return []DocumentSummary{}, 0, nil
}

func TestJobAttentionRulesAndPolicyExposure(t *testing.T) {
	now := time.Now().UTC()
	queued := &IngestionJobSummary{State: JobQueued, UpdatedAt: now}
	if !jobNeedsAttention(queued, now.Add(-11*time.Minute), now, 10*time.Minute) {
		t.Fatal("aged queued job did not need attention")
	}
	leased := &IngestionJobSummary{State: JobLeased, LeaseExpiresAt: ptrTime(now.Add(-time.Minute)), UpdatedAt: now}
	if !jobNeedsAttention(leased, now, now, 10*time.Minute) {
		t.Fatal("expired leased job did not need attention")
	}
	healthy := &IngestionJobSummary{State: JobQueued, UpdatedAt: now}
	if jobNeedsAttention(healthy, now.Add(-time.Minute), now, 10*time.Minute) {
		t.Fatal("healthy job needed attention")
	}
	service := NewIntakeService(nil, nil, DefaultIntakePolicy())
	policy := service.Policy()
	if policy.MaxFileBytes != 25_000_000 || policy.MaxMultipartRequestBytes != 27_000_000 || policy.MaxExtractionRunes != 1_200_000 {
		t.Fatalf("unexpected policy view: %+v", policy)
	}
}

func TestNormalizeVersionNotesTrimsAndBounds(t *testing.T) {
	blank := "   \n\t "
	if value, err := normalizeVersionNotes(&blank); err != nil || value != nil {
		t.Fatalf("blank notes = %+v err=%v", value, err)
	}
	if value, err := normalizeVersionNotes(nil); err != nil || value != nil {
		t.Fatalf("nil notes = %+v err=%v", value, err)
	}
	spaced := "  audit note  "
	value, err := normalizeVersionNotes(&spaced)
	if err != nil || value == nil || *value != "audit note" {
		t.Fatalf("trimmed notes = %+v err=%v", value, err)
	}
	atLimit := strings.Repeat("😀", MaxReviewNotesRunes)
	if value, err := normalizeVersionNotes(&atLimit); err != nil || value == nil || *value != atLimit {
		t.Fatalf("%d-rune notes rejected: %+v err=%v", MaxReviewNotesRunes, value, err)
	}
	overLimit := strings.Repeat("😀", MaxReviewNotesRunes+1)
	if _, err := normalizeVersionNotes(&overLimit); err == nil {
		t.Fatal("over-limit notes were accepted")
	} else {
		assertDomainCode(t, err, "INVALID_REQUEST")
	}
}

func TestNormalizeIntakeMetadataFields(t *testing.T) {
	language, academicYear, err := normalizeIntakeMetadataFields("", nil)
	if err != nil || language != "id" || academicYear != nil {
		t.Fatalf("default = %q %v %v", language, academicYear, err)
	}
	language, academicYear, err = normalizeIntakeMetadataFields("  en  ", nil)
	if err != nil || language != "en" || academicYear != nil {
		t.Fatalf("trim language = %q %v %v", language, academicYear, err)
	}
	blank := "  \t "
	language, academicYear, err = normalizeIntakeMetadataFields("id", &blank)
	if err != nil || language != "id" || academicYear != nil {
		t.Fatalf("blank academic year = %q %v %v", language, academicYear, err)
	}
	atLimit := strings.Repeat("😀", MaxMetadataFieldRunes)
	spacedLimit := "  " + atLimit + "  "
	language, academicYear, err = normalizeIntakeMetadataFields(atLimit, &spacedLimit)
	if err != nil || language != atLimit || academicYear == nil || *academicYear != atLimit {
		t.Fatalf("16-rune fields rejected: %q %v %v", language, academicYear, err)
	}
	overLimit := strings.Repeat("😀", MaxMetadataFieldRunes+1)
	for _, testCase := range []struct {
		name      string
		language  string
		academic  *string
		wantField string
	}{
		{name: "language", language: overLimit, wantField: "language"},
		{name: "academic year", language: "id", academic: &overLimit, wantField: "academic_year"},
	} {
		_, _, err := normalizeIntakeMetadataFields(testCase.language, testCase.academic)
		assertDomainCode(t, err, "INVALID_REQUEST")
		var domain *DomainError
		if !errors.As(err, &domain) || domain.Details["field"] != testCase.wantField || domain.Details["maximum"] != MaxMetadataFieldRunes {
			t.Fatalf("%s details = %#v", testCase.name, domain)
		}
	}
}

type metadataValidationStore struct {
	IntakeRepository
	scope        DocumentScope
	loadCalls    int
	reserveCalls int
}

func (s *metadataValidationStore) LoadDocumentScope(context.Context, uuid.UUID) (DocumentScope, error) {
	s.loadCalls++
	return s.scope, nil
}

func (s *metadataValidationStore) ReserveIntake(context.Context, IntakeReservationRequest) (IntakeReservation, error) {
	s.reserveCalls++
	return IntakeReservation{}, errors.New("unexpected reservation")
}

type recordingObjectStore struct {
	putCalls  int
	statCalls int
}

func (s *recordingObjectStore) Put(context.Context, string, io.Reader, int64, string) error {
	s.putCalls++
	return errors.New("unexpected object write")
}

func (s *recordingObjectStore) Open(context.Context, string) (io.ReadCloser, int64, error) {
	s.statCalls++
	return nil, 0, errors.New("unexpected object open")
}

func (s *recordingObjectStore) Stat(context.Context, string) (ObjectStat, error) {
	s.statCalls++
	return ObjectStat{}, errors.New("unexpected object stat")
}

func TestIntakeMetadataValidationRunsBeforeReservationOrObjectWrite(t *testing.T) {
	unitID := uuid.New()
	actor := access.Principal{UserID: uuid.New(), Assignments: []access.Assignment{{
		Scope: access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}}, Permissions: []string{PermissionCreate},
	}}}
	overLimit := strings.Repeat("😀", MaxMetadataFieldRunes+1)
	for _, testCase := range []struct {
		name     string
		language string
		academic *string
		field    string
	}{
		{name: "document language", language: overLimit, field: "language"},
		{name: "document academic year", language: "id", academic: &overLimit, field: "academic_year"},
		{name: "version language", language: overLimit, field: "language"},
		{name: "version academic year", language: "id", academic: &overLimit, field: "academic_year"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store := &metadataValidationStore{scope: DocumentScope{DocumentID: uuid.New(), UnitID: unitID}}
			objects := &recordingObjectStore{}
			service := NewIntakeService(store, objects, DefaultIntakePolicy())
			var err error
			if strings.HasPrefix(testCase.name, "document") {
				_, err = service.CreateDocument(context.Background(), CreateDocumentInput{
					Actor: actor, IdempotencyKey: "metadata-key", UploadAttempt: 1, Title: "Policy", EducationUnitID: unitID,
					Category: "general", Language: testCase.language, AcademicYear: testCase.academic,
					Filename: "source.txt", DeclaredContentType: "text/plain", Size: 3, Source: bytes.NewReader([]byte("abc")),
				})
			} else {
				_, err = service.CreateVersion(context.Background(), CreateVersionInput{
					Actor: actor, DocumentID: uuid.New(), IdempotencyKey: "metadata-key", UploadAttempt: 1,
					Language: testCase.language, AcademicYear: testCase.academic,
					Filename: "source.txt", DeclaredContentType: "text/plain", Size: 3, Source: bytes.NewReader([]byte("abc")),
				})
			}
			assertDomainCode(t, err, "INVALID_REQUEST")
			var domain *DomainError
			if !errors.As(err, &domain) || domain.Details["field"] != testCase.field || domain.Details["maximum"] != MaxMetadataFieldRunes {
				t.Fatalf("details = %#v", domain)
			}
			wantLoadCalls := 0
			if strings.HasPrefix(testCase.name, "version") {
				wantLoadCalls = 1
			}
			if store.loadCalls != wantLoadCalls || store.reserveCalls != 0 || objects.putCalls != 0 || objects.statCalls != 0 {
				t.Fatalf("invalid metadata touched store/objects: %+v %+v", store, objects)
			}
		})
	}
}

func assertDomainCode(t *testing.T, err error, want string) {
	t.Helper()
	code, ok := DomainErrorCode(err)
	if !ok || code != want {
		t.Fatalf("domain code = %q ok=%t, want %q: %v", code, ok, want, err)
	}
}

func ptrTime(value time.Time) *time.Time { return &value }
