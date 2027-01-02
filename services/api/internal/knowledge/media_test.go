package knowledge

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"reflect"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

func TestFailureCodeVocabularyIsExactly26StableCodes(t *testing.T) {
	expected := []string{
		"UNSUPPORTED_TYPE", "EXTRACT_CORRUPT", "EXTRACT_EMPTY", "EXTRACT_TOO_LARGE", "SOURCE_UNAVAILABLE", "INTERNAL",
		"PDF_ENCRYPTED", "PDF_CORRUPT", "PDF_PAGE_LIMIT", "PDF_TOOL_FAILED", "PDF_RENDER_FAILED",
		"IMAGE_PIXEL_LIMIT", "IMAGE_DECODE_ERROR",
		"OCR_DISABLED", "OCR_TIMEOUT", "OCR_RATE_LIMITED", "OCR_UPSTREAM_UNAVAILABLE", "OCR_AUTH_FAILED",
		"OCR_CONTENT_BLOCKED", "OCR_REQUEST_REJECTED", "OCR_RESPONSE_INVALID", "OCR_RESPONSE_TOO_LARGE",
		"OCR_TEXT_TRUNCATED", "OCR_JOB_TIMEOUT", "OCR_TIER_MISMATCH", "OCR_COST_LIMIT",
	}
	if len(expected) != 26 || len(FailureCodes) != 26 {
		t.Fatalf("failure code count = %d/%d, want 26", len(expected), len(FailureCodes))
	}
	seen := map[string]bool{}
	for _, code := range FailureCodes {
		if seen[code] {
			t.Fatalf("duplicate failure code %q", code)
		}
		seen[code] = true
		if !validFailureCode(code) {
			t.Fatalf("validFailureCode rejected %q", code)
		}
	}
	got, want := append([]string(nil), FailureCodes...), append([]string(nil), expected...)
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("failure codes = %v, want %v", got, want)
	}
	for _, invalid := range []string{"", "RAW_ERROR", "ocr_timeout", "UNKNOWN", "BAD CODE"} {
		if validFailureCode(invalid) {
			t.Fatalf("validFailureCode accepted %q", invalid)
		}
	}
}

func TestFailureCodeMappingForEveryMediaPath(t *testing.T) {
	direct := []string{
		FailurePDFEncrypted, FailurePDFCorrupt, FailurePDFPageLimit, FailurePDFToolFailed, FailurePDFRenderFailed,
		FailureImagePixelLimit, FailureImageDecodeError, FailureOCRDisabled, FailureOCRTimeout,
		FailureOCRRateLimited, FailureOCRUpstream, FailureOCRAuthFailed, FailureOCRContentBlocked,
		FailureOCRRequestRejected, FailureOCRResponseInvalid, FailureOCRResponseTooLarge,
		FailureOCRTextTruncated, FailureOCRJobTimeout, FailureOCRTierMismatch, FailureOCRCostLimit,
	}
	for _, code := range direct {
		got, retryable := ocrWorkerFailure(mediaFailure(code, nil), "source.pdf")
		if got != code || retryable {
			t.Fatalf("media failure %s mapped to %s retryable=%v", code, got, retryable)
		}
	}
	cases := []struct {
		name      string
		err       error
		filename  string
		want      string
		retryable bool
	}{
		{"storage unavailable", newKnowledgeError(CodeStorageUnavailable, "safe", nil), "source.png", FailureSourceUnavailable, true},
		{"source missing", newKnowledgeError(CodeSourceObjectNotFound, "safe", nil), "source.png", FailureSourceUnavailable, true},
		{"integrity", newKnowledgeError(CodeStorageIntegrityError, "safe", nil), "source.png", FailureExtractCorrupt, false},
		{"unsupported pdf", newKnowledgeError(CodeUnsupportedFileType, "safe", nil), "source.pdf", FailurePDFCorrupt, false},
		{"unsupported image", newKnowledgeError(CodeUnsupportedFileType, "safe", nil), "source.png", FailureImageDecodeError, false},
		{"empty", newKnowledgeError(CodeExtractionEmpty, "safe", nil), "source.png", FailureExtractEmpty, false},
		{"too large", newKnowledgeError(CodeExtractionTooLarge, "safe", nil), "source.png", FailureExtractTooLarge, false},
		{"unknown", errors.New("boom"), "source.png", FailureInternal, true},
	}
	for _, test := range cases {
		got, retryable := ocrWorkerFailure(test.err, test.filename)
		if got != test.want || retryable != test.retryable {
			t.Fatalf("%s mapped to %s retryable=%v, want %s/%v", test.name, got, retryable, test.want, test.retryable)
		}
	}
}

func TestIntakePolicyViewExposesExactMediaLimits(t *testing.T) {
	disabled := NewIntakeService(nil, nil, DefaultIntakePolicy()).Policy()
	if disabled.OCREnabled || !reflect.DeepEqual(disabled.SupportedFormats, []string{"txt", "md", "csv", "docx"}) {
		t.Fatalf("disabled policy = %+v", disabled)
	}
	if disabled.MaxImagePixels != 40_000_000 || disabled.MaxImageSidePX != 8192 || disabled.MaxPDFPages != 50 ||
		disabled.MaxOCRPagesPerVersion != 50 || disabled.OCRPageTimeoutMS != 30_000 || disabled.OCRJobTimeoutMS != 600_000 ||
		disabled.MaxOCRResponseBytes != 8_388_608 {
		t.Fatalf("disabled limits = %+v", disabled)
	}
	policy := DefaultIntakePolicy()
	policy.OCREnabled = true
	enabled := NewIntakeService(nil, nil, policy).Policy()
	wantFormats := []string{"txt", "md", "csv", "docx", "png", "jpg", "jpeg", "webp", "pdf"}
	if !enabled.OCREnabled || !reflect.DeepEqual(enabled.SupportedFormats, wantFormats) {
		t.Fatalf("enabled policy = %+v", enabled)
	}
	if DefaultMaxFileBytes != 25_000_000 || DefaultMaxExtractionBytes != 5_242_880 || DefaultMaxExtractionRunes != 1_200_000 {
		t.Fatalf("frozen limits changed")
	}
	if DefaultOCRWorkerConcurrency != 4 || DefaultOCRMaxWorkerReplicas != 2 {
		t.Fatalf("OCR worker bounds changed")
	}
}

func makeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	if width != 2 || height != 2 {
		return pngHeaderOnly(width, height)
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngHeaderOnly(width, height int) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = 8
	ihdr[9] = 2
	chunk := append([]byte("IHDR"), ihdr...)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(ihdr)))
	buf.Write(length[:])
	buf.Write(chunk)
	var crc [4]byte
	binary.BigEndian.PutUint32(crc[:], crc32.ChecksumIEEE(chunk))
	buf.Write(crc[:])
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{G: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTestWebP(width, height int) []byte {
	data := make([]byte, 30)
	copy(data[0:4], "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	copy(data[8:12], "WEBP")
	copy(data[12:16], "VP8X")
	binary.LittleEndian.PutUint32(data[16:20], 10)
	w := width - 1
	h := height - 1
	data[24] = byte(w)
	data[25] = byte(w >> 8)
	data[26] = byte(w >> 16)
	data[27] = byte(h)
	data[28] = byte(h >> 8)
	data[29] = byte(h >> 16)
	return data
}

func mediaPolicy(enabled bool) IntakePolicy {
	policy := DefaultIntakePolicy()
	policy.OCREnabled = enabled
	return policy
}

func TestMediaValidationIsGatedByOCRFlag(t *testing.T) {
	pngData := makeTestPNG(t, 2, 2)
	jpegData := makeTestJPEG(t)
	webpData := makeTestWebP(1200, 1600)
	pdfData := []byte("%PDF-1.7\nsynthetic\n")
	cases := []struct {
		filename, mime string
		data           []byte
		format         SourceFormat
		canonicalMIME  string
	}{
		{"source.png", "image/png", pngData, FormatPNG, MIMEPNG},
		{"source.jpg", "image/jpeg", jpegData, FormatJPG, MIMEJPEG},
		{"source.jpeg", "image/jpeg", jpegData, FormatJPG, MIMEJPEG},
		{"source.webp", "image/webp", webpData, FormatWEBP, MIMEWEBP},
		{"source.pdf", "application/pdf", pdfData, FormatPDF, MIMEPDF},
	}
	for _, test := range cases {
		t.Run(test.filename, func(t *testing.T) {
			_, err := ValidateSourceWithPolicy(context.Background(), SourceInput{
				Filename: test.filename, DeclaredContentType: test.mime, Size: int64(len(test.data)), Reader: bytes.NewReader(test.data),
			}, mediaPolicy(false))
			if code, _ := ErrorCodeOf(err); code != CodeUnsupportedFileType {
				t.Fatalf("disabled OCR error = %v code=%s", err, code)
			}
			info, err := ValidateSourceWithPolicy(context.Background(), SourceInput{
				Filename: test.filename, DeclaredContentType: test.mime, Size: int64(len(test.data)), Reader: bytes.NewReader(test.data),
			}, mediaPolicy(true))
			if err != nil {
				t.Fatalf("enabled source rejected: %v", err)
			}
			if info.Format != test.format || info.MIME != test.canonicalMIME {
				t.Fatalf("info = %+v, want %s/%s", info, test.format, test.canonicalMIME)
			}
			if jobKindForFormat(info.Format) != JobKindOCR {
				t.Fatalf("job kind = %s", jobKindForFormat(info.Format))
			}
		})
	}
	if jobKindForFormat(FormatTXT) != JobKindExtract || jobKindForMIME("text/plain") != JobKindExtract {
		t.Fatal("text source did not map to extract job")
	}
}

func TestMediaValidationRejectsSpoofingAndBadHeaders(t *testing.T) {
	pngData := makeTestPNG(t, 2, 2)
	pdfData := []byte("%PDF-1.7\nsynthetic\n")
	cases := []struct {
		name, filename, mime string
		data                 []byte
		wantCode             ErrorCode
	}{
		{"pdf declared as text", "source.pdf", "text/plain", pdfData, CodeUnsupportedFileType},
		{"pdf with png extension", "source.png", "image/png", pdfData, CodeUnsupportedFileType},
		{"png with pdf extension", "source.pdf", "application/pdf", pngData, CodeUnsupportedFileType},
		{"text with png extension", "source.png", "image/png", []byte("not an image"), CodeUnsupportedFileType},
		{"uppercase extension", "source.PNG", "image/png", pngData, CodeUnsupportedFileType},
		{"gif extension", "source.gif", "image/gif", []byte("GIF89a"), CodeUnsupportedFileType},
		{"svg extension", "source.svg", "image/svg+xml", []byte("<svg/>"), CodeUnsupportedFileType},
		{"corrupt png header", "source.png", "image/png", append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("broken")...), CodeImageDecodeError},
		{"corrupt webp", "source.webp", "image/webp", append([]byte("RIFF\x10\x00\x00\x00WEBP"), []byte("VP8Xshort")...), CodeImageDecodeError},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := ValidateSourceWithPolicy(context.Background(), SourceInput{
				Filename: test.filename, DeclaredContentType: test.mime, Size: int64(len(test.data)), Reader: bytes.NewReader(test.data),
			}, mediaPolicy(true))
			code, _ := ErrorCodeOf(err)
			if code != test.wantCode {
				t.Fatalf("code = %q err=%v, want %q", code, err, test.wantCode)
			}
		})
	}
	err := func() error {
		policy := mediaPolicy(true)
		_, err := ValidateSourceWithPolicy(context.Background(), SourceInput{
			Filename: "source.png", DeclaredContentType: "image/png", Size: DefaultMaxFileBytes + 1, Reader: bytes.NewReader(nil),
		}, policy)
		return err
	}()
	if code, _ := ErrorCodeOf(err); code != CodeFileTooLarge {
		t.Fatalf("oversize code = %q", code)
	}
}

func TestImageDimensionLimits(t *testing.T) {
	policy := mediaPolicy(true)
	validate := func(width, height int) error {
		data := makeTestPNG(t, width, height)
		_, err := ValidateSourceWithPolicy(context.Background(), SourceInput{
			Filename: "source.png", DeclaredContentType: "image/png", Size: int64(len(data)), Reader: bytes.NewReader(data),
		}, policy)
		return err
	}
	if err := validate(8000, 5000); err != nil {
		t.Fatalf("40MP boundary rejected: %v", err)
	}
	if err := validate(8192, 1000); err != nil {
		t.Fatalf("8192 side boundary rejected: %v", err)
	}
	for _, dims := range [][2]int{{8000, 6000}, {9000, 1000}, {8193, 10}} {
		err := validate(dims[0], dims[1])
		code, _ := ErrorCodeOf(err)
		if code != CodeImagePixelLimit {
			t.Fatalf("%v code = %q err=%v", dims, code, err)
		}
		details := ErrorDetails(err)
		if details["max_pixels"] != int64(40_000_000) || details["max_side_px"] != 8192 {
			t.Fatalf("%v details = %#v", dims, details)
		}
	}
	if _, _, _, err := ImageDimensions(makeTestWebP(1200, 1600)); err != nil {
		t.Fatalf("webp header rejected: %v", err)
	}
}

type mediaIntakeRepo struct {
	IntakeRepository
	reservation IntakeReservation
	finalized   *FinalizeIntakeParams
	reserveN    int
	replay      *CreateIntakeResult
}

func (r *mediaIntakeRepo) ReserveIntake(_ context.Context, _ IntakeReservationRequest) (IntakeReservation, error) {
	r.reserveN++
	res := r.reservation
	if res.PlannedObjectKey == "" {
		res = IntakeReservation{
			ID: uuid.New(), Operation: OperationCreateDocument,
			PlannedDocumentID: uuid.New(), PlannedVersionID: uuid.New(),
			PlannedVersionNumber: 1, PlannedObjectKey: "knowledge/00000000-0000-4000-8000-000000000001/00000000-0000-4000-8000-000000000002/v1/00000000-0000-4000-8000-000000000003.png",
			Fingerprint: "fingerprint",
		}
	}
	res.Replay = r.replay
	return res, nil
}

func (r *mediaIntakeRepo) FinalizeIntake(_ context.Context, params FinalizeIntakeParams) (CreateIntakeResult, error) {
	copy := params
	r.finalized = &copy
	return CreateIntakeResult{}, nil
}

type memoryObjectStore struct {
	objects map[string][]byte
}

func (s *memoryObjectStore) Put(_ context.Context, key string, r io.Reader, size int64, _ string) error {
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return errors.New("size mismatch")
	}
	s.objects[key] = data
	return nil
}

func (s *memoryObjectStore) Open(_ context.Context, key string) (io.ReadCloser, int64, error) {
	data, ok := s.objects[key]
	if !ok {
		return nil, 0, newKnowledgeError(CodeSourceObjectNotFound, "The source file is missing.", nil)
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
}

func (s *memoryObjectStore) Stat(_ context.Context, key string) (ObjectStat, error) {
	data, ok := s.objects[key]
	if !ok {
		return ObjectStat{}, newKnowledgeError(CodeSourceObjectNotFound, "The source file is missing.", nil)
	}
	return ObjectStat{Size: int64(len(data))}, nil
}

func mediaActor() access.Principal {
	unitID := uuid.New()
	return access.Principal{
		UserID: uuid.New(),
		Assignments: []access.Assignment{{
			Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
			Permissions: []string{PermissionCreate, PermissionRead},
		}},
	}
}

func mediaCreateInput(t *testing.T, actor access.Principal, filename, mime string, data []byte) CreateDocumentInput {
	t.Helper()
	unitID := actor.Assignments[0].Scope.EducationUnitIDs[0]
	return CreateDocumentInput{
		Actor: actor, IdempotencyKey: "media-key-1", UploadAttempt: 1,
		Title: "Media", EducationUnitID: unitID, Category: "general",
		Filename: filename, DeclaredContentType: mime, Size: int64(len(data)), Source: bytes.NewReader(data),
	}
}

type archivedSourceRepo struct {
	IntakeRepository
	scope  VersionScope
	source SourceLookup
}

func (r *archivedSourceRepo) LoadVersionScope(context.Context, uuid.UUID, uuid.UUID) (VersionScope, error) {
	return r.scope, nil
}

func (r *archivedSourceRepo) LoadSource(context.Context, uuid.UUID, uuid.UUID) (SourceLookup, error) {
	return r.source, nil
}

func TestPreviewSourceEligibilityAllowsArchivedVersionsLikeSource(t *testing.T) {
	actor := mediaActor()
	unitID := actor.Assignments[0].Scope.EducationUnitIDs[0]
	documentID, versionID := uuid.New(), uuid.New()
	payload := makeTestPNG(t, 2, 2)
	key := "knowledge/00000000-0000-4000-8000-000000000001/00000000-0000-4000-8000-000000000002/v1/00000000-0000-4000-8000-000000000003.png"
	repo := &archivedSourceRepo{
		scope: VersionScope{
			DocumentScope: DocumentScope{DocumentID: documentID, UnitID: unitID, Status: "archived", LatestVersionStatus: "archived"},
			VersionID:     versionID, VersionStatus: "archived",
		},
		source: SourceLookup{
			DocumentID: documentID, VersionID: versionID, UnitID: unitID, ObjectKey: key,
			Filename: "arsip.png", MIMEType: MIMEPNG, SizeBytes: int64Ptr64(int64(len(payload))),
		},
	}
	service := NewIntakeService(repo, &memoryObjectStore{objects: map[string][]byte{key: payload}}, mediaPolicy(true))
	source, err := service.Source(context.Background(), actor, documentID, versionID)
	if err != nil {
		t.Fatalf("archived source rejected: %v", err)
	}
	if !IsPreviewableMIME(source.MIMEType) || source.SizeBytes == nil || *source.SizeBytes != int64(len(payload)) {
		t.Fatalf("source = %+v", source)
	}
	otherUnitActor := mediaActor()
	if _, err := service.Source(context.Background(), otherUnitActor, documentID, versionID); func() bool {
		code, _ := DomainErrorCode(err)
		return code == "SCOPE_FORBIDDEN"
	}() != true {
		t.Fatalf("out-of-unit archived source error = %v", err)
	}
}

func int64Ptr64(v int64) *int64 { return &v }

func TestIntakeSelectsOCRJobKindAndReportsPixelDetails(t *testing.T) {
	actor := mediaActor()
	pngData := makeTestPNG(t, 2, 2)
	for _, test := range []struct {
		name, filename, mime string
		data                 []byte
		wantKind             string
		wantMIME             string
	}{
		{"png", "source.png", "image/png", pngData, JobKindOCR, MIMEPNG},
		{"pdf", "source.pdf", "application/pdf", []byte("%PDF-1.7\nsynthetic\n"), JobKindOCR, MIMEPDF},
		{"text", "source.txt", "text/plain", []byte("plain text source"), JobKindExtract, "text/plain"},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := &mediaIntakeRepo{}
			store := &memoryObjectStore{}
			service := NewIntakeService(repo, store, mediaPolicy(true))
			if _, err := service.CreateDocument(context.Background(), mediaCreateInput(t, actor, test.filename, test.mime, test.data)); err != nil {
				t.Fatal(err)
			}
			if repo.finalized == nil || repo.finalized.JobKind != test.wantKind || repo.finalized.MIMEType != test.wantMIME {
				t.Fatalf("finalized = %+v", repo.finalized)
			}
			if len(store.objects) != 1 {
				t.Fatalf("stored objects = %d", len(store.objects))
			}
		})
	}

	disabledService := NewIntakeService(&mediaIntakeRepo{}, &memoryObjectStore{}, mediaPolicy(false))
	_, err := disabledService.CreateDocument(context.Background(), mediaCreateInput(t, actor, "source.png", "image/png", pngData))
	if code, _ := DomainErrorCode(err); code != "UNSUPPORTED_FILE_TYPE" {
		t.Fatalf("disabled media upload code = %q err=%v", code, err)
	}

	bigData := makeTestPNG(t, 8000, 6000)
	_, err = NewIntakeService(&mediaIntakeRepo{}, &memoryObjectStore{}, mediaPolicy(true)).
		CreateDocument(context.Background(), mediaCreateInput(t, actor, "source.png", "image/png", bigData))
	var domain *DomainError
	if !errors.As(err, &domain) || domain.Code != "IMAGE_PIXEL_LIMIT" ||
		domain.Details["max_pixels"] != int64(40_000_000) || domain.Details["max_side_px"] != 8192 {
		t.Fatalf("pixel limit error = %#v err=%v", domain, err)
	}

	repo := &mediaIntakeRepo{replay: &CreateIntakeResult{Document: DocumentSummary{ID: uuid.New()}, Version: VersionSummary{ID: uuid.New()}}}
	store := &memoryObjectStore{}
	replayService := NewIntakeService(repo, store, mediaPolicy(true))
	result, err := replayService.CreateDocument(context.Background(), mediaCreateInput(t, actor, "source.png", "image/png", pngData))
	if err != nil || !result.Replayed || repo.finalized != nil || len(store.objects) != 0 || repo.reserveN != 1 {
		t.Fatalf("media replay = %+v err=%v finalized=%v objects=%d reserves=%d", result, err, repo.finalized, len(store.objects), repo.reserveN)
	}
}
