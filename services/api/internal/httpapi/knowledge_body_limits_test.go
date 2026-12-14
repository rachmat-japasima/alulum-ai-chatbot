package httpapi

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func multipartWriter(buffer *bytes.Buffer) *multipart.Writer { return multipart.NewWriter(buffer) }

func writeFilePart(t *testing.T, writer *multipart.Writer, filename string, data []byte) {
	t.Helper()
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	header.Set("Content-Type", "text/plain")
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatalf("create file part: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write file part: %v", err)
	}
}

func tinyLimits(tempDir string) knowledgeMultipartLimits {
	return knowledgeMultipartLimits{MaxFileBytes: 100, MaxRequestBytes: 4096, TempDir: tempDir}
}

func plainUpload(t *testing.T, fields map[string]string, filename string, data []byte) uploadFixture {
	t.Helper()
	return newUpload(t, fields, filename, "text/plain", data)
}

func TestKnowledgeMultipartExactFileCap(t *testing.T) {
	tempDir := t.TempDir()
	upload := plainUpload(t, nil, "a.txt", bytes.Repeat([]byte("a"), 100))
	c, _ := newTestContext(t, http.MethodPost, "/", upload.body)
	c.Request.Header.Set("Content-Type", upload.contentType)

	result, httpErr := readKnowledgeUpload(c, map[string]struct{}{}, tinyLimits(tempDir))
	if httpErr != nil {
		t.Fatalf("exact cap rejected: %s", httpErr.Code)
	}
	if result.Size != 100 || len(result.SHA256) != 64 {
		t.Fatalf("unexpected upload: size=%d sha=%q", result.Size, result.SHA256)
	}
	result.Close()
	assertTempDirEmpty(t, tempDir)
}

func TestKnowledgeMultipartFileCapPlusOne(t *testing.T) {
	tempDir := t.TempDir()
	upload := plainUpload(t, nil, "a.txt", bytes.Repeat([]byte("a"), 101))
	c, _ := newTestContext(t, http.MethodPost, "/", upload.body)
	c.Request.Header.Set("Content-Type", upload.contentType)

	_, httpErr := readKnowledgeUpload(c, map[string]struct{}{}, tinyLimits(tempDir))
	if httpErr == nil || httpErr.Status != http.StatusRequestEntityTooLarge || httpErr.Code != "FILE_TOO_LARGE" {
		t.Fatalf("unexpected error: %#v", httpErr)
	}
	assertTempDirEmpty(t, tempDir)
}

func TestKnowledgeMultipartRequestCapPlusOne(t *testing.T) {
	tempDir := t.TempDir()
	upload := plainUpload(t, nil, "a.txt", []byte("small"))
	c, _ := newTestContext(t, http.MethodPost, "/", upload.body)
	c.Request.Header.Set("Content-Type", upload.contentType)
	c.Request.ContentLength = 4097

	_, httpErr := readKnowledgeUpload(c, map[string]struct{}{}, tinyLimits(tempDir))
	if httpErr == nil || httpErr.Status != http.StatusRequestEntityTooLarge || httpErr.Code != "REQUEST_TOO_LARGE" {
		t.Fatalf("unexpected error: %#v", httpErr)
	}
	assertTempDirEmpty(t, tempDir)
}

func TestKnowledgeMultipartUnknownLengthStreams(t *testing.T) {
	tempDir := t.TempDir()
	upload := plainUpload(t, nil, "a.txt", bytes.Repeat([]byte("a"), 101))
	c, _ := newTestContext(t, http.MethodPost, "/", upload.body)
	c.Request.Header.Set("Content-Type", upload.contentType)
	c.Request.ContentLength = -1

	_, httpErr := readKnowledgeUpload(c, map[string]struct{}{}, tinyLimits(tempDir))
	if httpErr == nil || httpErr.Code != "FILE_TOO_LARGE" {
		t.Fatalf("unexpected error: %#v", httpErr)
	}
	assertTempDirEmpty(t, tempDir)

	requestUpload := plainUpload(t, nil, "a.txt", bytes.Repeat([]byte("a"), 2000))
	c, _ = newTestContext(t, http.MethodPost, "/", requestUpload.body)
	c.Request.Header.Set("Content-Type", requestUpload.contentType)
	c.Request.ContentLength = -1
	_, httpErr = readKnowledgeUpload(c, map[string]struct{}{}, knowledgeMultipartLimits{MaxFileBytes: 4096, MaxRequestBytes: 1024, TempDir: tempDir})
	if httpErr == nil || httpErr.Code != "REQUEST_TOO_LARGE" {
		t.Fatalf("unexpected streamed request error: %#v", httpErr)
	}
	assertTempDirEmpty(t, tempDir)
}

func TestKnowledgeMultipartRejectsParts(t *testing.T) {
	tempDir := t.TempDir()
	allowed := map[string]struct{}{"title": {}}
	fixtures := []struct {
		name string
		body func(t *testing.T) uploadFixture
		code string
	}{
		{
			name: "unknown field",
			body: func(t *testing.T) uploadFixture {
				return plainUpload(t, map[string]string{"evil": "x"}, "a.txt", []byte("x"))
			},
			code: "INVALID_MULTIPART",
		},
		{
			name: "duplicate text field",
			body: func(t *testing.T) uploadFixture {
				var buffer bytes.Buffer
				writer := multipartWriter(&buffer)
				_ = writer.WriteField("title", "one")
				_ = writer.WriteField("title", "two")
				writeFilePart(t, writer, "a.txt", []byte("x"))
				_ = writer.Close()
				return uploadFixture{body: &buffer, contentType: writer.FormDataContentType()}
			},
			code: "INVALID_MULTIPART",
		},
		{
			name: "missing file",
			body: func(t *testing.T) uploadFixture {
				return plainUpload(t, nil, "", []byte("x"))
			},
			code: "MISSING_FILE",
		},
		{
			name: "empty filename part",
			body: func(t *testing.T) uploadFixture {
				var buffer bytes.Buffer
				writer := multipartWriter(&buffer)
				writeFilePart(t, writer, "", []byte("x"))
				_ = writer.Close()
				return uploadFixture{body: &buffer, contentType: writer.FormDataContentType()}
			},
			code: "INVALID_MULTIPART",
		},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			upload := fixture.body(t)
			c, _ := newTestContext(t, http.MethodPost, "/", upload.body)
			c.Request.Header.Set("Content-Type", upload.contentType)
			_, httpErr := readKnowledgeUpload(c, allowed, tinyLimits(tempDir))
			if httpErr == nil || httpErr.Code != fixture.code {
				t.Fatalf("unexpected error: %#v", httpErr)
			}
			assertTempDirEmpty(t, tempDir)
		})
	}
}

func TestKnowledgeMultipartContentTypeBoundary(t *testing.T) {
	tempDir := t.TempDir()
	cases := []struct {
		contentType func(upload uploadFixture) string
		status      int
		code        string
	}{
		{func(upload uploadFixture) string { return "application/x-www-form-urlencoded" }, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE"},
		{func(upload uploadFixture) string { return "multipart/form-data" }, http.StatusBadRequest, "INVALID_MULTIPART"},
		{func(upload uploadFixture) string { return upload.contentType }, 0, ""},
	}
	for _, testCase := range cases {
		upload := plainUpload(t, nil, "a.txt", []byte("x"))
		c, _ := newTestContext(t, http.MethodPost, "/", upload.body)
		c.Request.Header.Set("Content-Type", testCase.contentType(upload))
		result, httpErr := readKnowledgeUpload(c, map[string]struct{}{}, tinyLimits(tempDir))
		if testCase.status == 0 {
			if httpErr != nil {
				t.Fatalf("valid content type rejected: %#v", httpErr)
			}
			result.Close()
			continue
		}
		if httpErr == nil || httpErr.Status != testCase.status || httpErr.Code != testCase.code {
			t.Fatalf("content-type case error: %#v", httpErr)
		}
	}
	assertTempDirEmpty(t, tempDir)
}

func TestKnowledgeMultipartTimeoutMapping(t *testing.T) {
	if httpErr := multipartReadError(os.ErrDeadlineExceeded); httpErr == nil || httpErr.Status != http.StatusRequestTimeout || httpErr.Code != "REQUEST_TIMEOUT" {
		t.Fatalf("unexpected deadline error: %#v", httpErr)
	}
	if httpErr := multipartReadError(timeoutError{}); httpErr == nil || httpErr.Code != "REQUEST_TIMEOUT" {
		t.Fatalf("unexpected timeout error: %#v", httpErr)
	}
	if !isKnowledgeReadTimeout(timeoutError{}) || isKnowledgeReadTimeout(io.EOF) {
		t.Fatalf("timeout detection failed")
	}

	tempDir := t.TempDir()
	c, _ := newTestContext(t, http.MethodPost, "/", nil)
	c.Request.Body = io.NopCloser(timeoutReader{})
	c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=abc123")
	_, httpErr := readKnowledgeUpload(c, map[string]struct{}{}, tinyLimits(tempDir))
	if httpErr == nil || httpErr.Status != http.StatusRequestTimeout || httpErr.Code != "REQUEST_TIMEOUT" {
		t.Fatalf("unexpected streamed timeout error: %#v", httpErr)
	}
	assertTempDirEmpty(t, tempDir)
}

type timeoutError struct{}

func (timeoutError) Error() string { return "i/o timeout" }
func (timeoutError) Timeout() bool { return true }

type timeoutReader struct{}

func (timeoutReader) Read([]byte) (int, error) { return 0, timeoutError{} }

// TestKnowledgeBodyLimitReplacesDefaultCap proves the global 1 MiB middleware
// does not block a knowledge route's larger cap. K6 installs
// knowledgeBodyLimit per route; the handler-side call is the same seam.
func TestKnowledgeBodyLimitReplacesDefaultCap(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 1536*1024)
	engine := gin.New()
	engine.Use(requestSizeLimit(1 << 20))
	engine.Use(knowledgeBodyLimit(2 << 20))
	engine.POST("/upload", func(c *gin.Context) {
		if _, err := io.Copy(io.Discard, c.Request.Body); err != nil {
			writeError(c, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "The upload form is too large.", nil)
			return
		}
		writeData(c, http.StatusOK, gin.H{"ok": true}, nil)
	})

	request := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(payload))
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("override status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	blocked := gin.New()
	blocked.Use(requestSizeLimit(1 << 20))
	blocked.POST("/upload", func(c *gin.Context) {
		if _, err := io.Copy(io.Discard, c.Request.Body); err != nil {
			writeError(c, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "The upload form is too large.", nil)
			return
		}
		writeData(c, http.StatusOK, gin.H{"ok": true}, nil)
	})
	recorder = httptest.NewRecorder()
	blocked.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(payload)))
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("default cap status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestKnowledgeBodySeamsAreConstructible(t *testing.T) {
	if knowledgeBodyLimit(1) == nil || knowledgeBodyDeadline(time.Second) == nil {
		t.Fatal("knowledge body middleware seam is nil")
	}
	engine := gin.New()
	engine.Use(knowledgeBodyDeadline(120 * time.Second))
	engine.GET("/x", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/x", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status=%d", recorder.Code)
	}
}

func TestKnowledgeContentDispositionFallback(t *testing.T) {
	disposition := knowledgeContentDisposition(`../../etc/Policy "2026" – v1.txt`)
	if strings.ContainsAny(disposition, "\r\n") {
		t.Fatalf("control characters in disposition: %q", disposition)
	}
	if !strings.Contains(disposition, `filename="Policy_2026_v1.txt"`) {
		t.Fatalf("unexpected fallback: %q", disposition)
	}
	if !strings.Contains(disposition, "filename*=UTF-8''") {
		t.Fatalf("missing RFC 5987 parameter: %q", disposition)
	}
}
