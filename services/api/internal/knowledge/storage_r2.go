package knowledge

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// R2StoreConfig is the server-only configuration for the Cloudflare R2
// adapter. Endpoint, credentials, and secrets are never included in errors.
type R2StoreConfig struct {
	Endpoint        string
	Bucket          string
	Prefix          string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	MaxPutBytes     int64
}

type r2Object interface {
	io.ReadCloser
	Stat() (minio.ObjectInfo, error)
}

type r2Client interface {
	BucketExists(ctx context.Context, bucketName string) (bool, error)
	PutObject(ctx context.Context, bucketName, objectName string, reader io.Reader, objectSize int64, opts minio.PutObjectOptions) (minio.UploadInfo, error)
	StatObject(ctx context.Context, bucketName, objectName string, opts minio.StatObjectOptions) (minio.ObjectInfo, error)
	GetObject(ctx context.Context, bucketName, objectName string, opts minio.GetObjectOptions) (r2Object, error)
	RemoveObject(ctx context.Context, bucketName, objectName string, opts minio.RemoveObjectOptions) error
}

type minioR2Client struct {
	client *minio.Client
}

func (c *minioR2Client) BucketExists(ctx context.Context, bucketName string) (bool, error) {
	return c.client.BucketExists(ctx, bucketName)
}

func (c *minioR2Client) PutObject(ctx context.Context, bucketName, objectName string, reader io.Reader, objectSize int64, opts minio.PutObjectOptions) (minio.UploadInfo, error) {
	return c.client.PutObject(ctx, bucketName, objectName, reader, objectSize, opts)
}

func (c *minioR2Client) StatObject(ctx context.Context, bucketName, objectName string, opts minio.StatObjectOptions) (minio.ObjectInfo, error) {
	return c.client.StatObject(ctx, bucketName, objectName, opts)
}

func (c *minioR2Client) GetObject(ctx context.Context, bucketName, objectName string, opts minio.GetObjectOptions) (r2Object, error) {
	object, err := c.client.GetObject(ctx, bucketName, objectName, opts)
	if err != nil {
		return nil, err
	}
	return object, nil
}

func (c *minioR2Client) RemoveObject(ctx context.Context, bucketName, objectName string, opts minio.RemoveObjectOptions) error {
	return c.client.RemoveObject(ctx, bucketName, objectName, opts)
}

// R2ObjectStore stores knowledge source objects under an opaque prefix in a
// private S3-compatible bucket. Put is an atomic single PUT with
// If-None-Match: *; the caller key stays opaque and is never derived from a
// filename.
type R2ObjectStore struct {
	client      r2Client
	bucket      string
	prefix      string
	maxPutBytes int64
}

var (
	r2BucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	r2PrefixPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*$`)
	r2RegionPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

func NewR2ObjectStore(cfg R2StoreConfig) (*R2ObjectStore, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	parsed, err := url.ParseRequestURI(endpoint)
	if err != nil || parsed.Host == "" || parsed.User != nil ||
		(parsed.Scheme != "https" && parsed.Scheme != "http") ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("knowledge R2 endpoint must be an absolute URL without path, query, or fragment")
	}
	if parsed.Scheme == "http" && !isLoopbackHost(parsed.Hostname()) {
		return nil, errors.New("knowledge R2 endpoint must use https")
	}
	bucket := strings.TrimSpace(cfg.Bucket)
	if !r2BucketPattern.MatchString(bucket) || strings.Contains(bucket, "..") || net.ParseIP(bucket) != nil {
		return nil, errors.New("knowledge R2 bucket name is invalid")
	}
	prefix := strings.TrimSpace(cfg.Prefix)
	if prefix != "" && (len(prefix) > 512 || !r2PrefixPattern.MatchString(prefix) || hasDotPrefixSegment(prefix)) {
		return nil, errors.New("knowledge R2 prefix is invalid")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "auto"
	}
	if !r2RegionPattern.MatchString(region) {
		return nil, errors.New("knowledge R2 region is invalid")
	}
	accessKeyID := strings.TrimSpace(cfg.AccessKeyID)
	secretAccessKey := strings.TrimSpace(cfg.SecretAccessKey)
	if accessKeyID == "" || secretAccessKey == "" ||
		strings.ContainsAny(accessKeyID, "\r\n") || strings.ContainsAny(secretAccessKey, "\r\n") {
		return nil, errors.New("knowledge R2 credentials are required")
	}
	maxPutBytes := cfg.MaxPutBytes
	if maxPutBytes == 0 {
		maxPutBytes = DefaultMaxFileBytes
	}
	if maxPutBytes < 1 {
		return nil, errors.New("knowledge R2 maximum put size must be positive")
	}
	client, err := minio.New(parsed.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(accessKeyID, secretAccessKey, ""),
		Secure:       parsed.Scheme == "https",
		Region:       region,
		BucketLookup: minio.BucketLookupPath,
		MaxRetries:   1,
	})
	if err != nil {
		return nil, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", nil)
	}
	return newR2ObjectStore(&minioR2Client{client: client}, bucket, prefix, maxPutBytes), nil
}

func newR2ObjectStore(client r2Client, bucket, prefix string, maxPutBytes int64) *R2ObjectStore {
	if maxPutBytes <= 0 {
		maxPutBytes = DefaultMaxFileBytes
	}
	return &R2ObjectStore{client: client, bucket: bucket, prefix: prefix, maxPutBytes: maxPutBytes}
}

func (s *R2ObjectStore) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if err := ctx.Err(); err != nil {
		return storageUnavailable(err)
	}
	if err := ValidateObjectKey(key); err != nil {
		return err
	}
	if r == nil || size < 0 || size > s.maxPutBytes || strings.TrimSpace(contentType) == "" ||
		strings.ContainsAny(contentType, "\r\n") || len(contentType) > 255 {
		return newKnowledgeError(CodeStorageIntegrityError, "The source metadata is invalid.", nil)
	}
	if size == 0 {
		var probe [1]byte
		read, err := r.Read(probe[:])
		if read > 0 {
			return newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", errSourceSizeMismatch)
		}
		if err != nil && !errors.Is(err, io.EOF) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return storageUnavailable(ctxErr)
			}
			return storageUnavailable(err)
		}
	}
	reader := r
	var exact *exactSizeReader
	if size > 0 {
		exact = &exactSizeReader{reader: r, remaining: size}
		reader = exact
	}
	opts := minio.PutObjectOptions{
		ContentType:          contentType,
		DisableMultipart:     true, // ponytail: single PUT covers the 25 MB contract; use multipart + conditional complete when the limit exceeds 5 GiB.
		DisableContentSha256: true,
	}
	opts.SetMatchETagExcept("*")
	_, err := s.client.PutObject(ctx, s.bucket, s.remoteKey(key), reader, size, opts)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return storageUnavailable(ctxErr)
		}
		if exact != nil && exact.err != nil {
			if errors.Is(exact.err, errSourceSizeMismatch) || errors.Is(exact.err, io.ErrUnexpectedEOF) {
				return newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", exact.err)
			}
			if errors.Is(exact.err, context.Canceled) || errors.Is(exact.err, context.DeadlineExceeded) {
				return storageUnavailable(exact.err)
			}
		}
		return mapR2WriteError(err)
	}
	return nil
}

func (s *R2ObjectStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, storageUnavailable(err)
	}
	if err := ValidateObjectKey(key); err != nil {
		return nil, 0, err
	}
	object, err := s.client.GetObject(ctx, s.bucket, s.remoteKey(key), minio.GetObjectOptions{})
	if err != nil {
		return nil, 0, mapR2ReadError(err, true)
	}
	info, err := object.Stat()
	if err != nil {
		_ = object.Close()
		return nil, 0, mapR2ReadError(err, true)
	}
	return &r2ObjectReader{object: object}, info.Size, nil
}

func (s *R2ObjectStore) Stat(ctx context.Context, key string) (ObjectStat, error) {
	if err := ctx.Err(); err != nil {
		return ObjectStat{}, storageUnavailable(err)
	}
	if err := ValidateObjectKey(key); err != nil {
		return ObjectStat{}, err
	}
	info, err := s.client.StatObject(ctx, s.bucket, s.remoteKey(key), minio.StatObjectOptions{})
	if err != nil {
		return ObjectStat{}, mapR2ReadError(err, true)
	}
	return ObjectStat{Key: key, Size: info.Size, ModifiedTime: info.LastModified, Mode: fs.FileMode(0o640)}, nil
}

// Delete is for explicit authorized cleanup only. Runtime API/worker use the
// owner-accepted bucket-scoped static R2 Object Read & Write token (includes
// DeleteObject); runtime code does not call Delete, and a denial maps to
// STORAGE_UNAVAILABLE.
func (s *R2ObjectStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return storageUnavailable(err)
	}
	if err := ValidateObjectKey(key); err != nil {
		return err
	}
	if _, err := s.Stat(ctx, key); err != nil {
		return err
	}
	if err := s.client.RemoveObject(ctx, s.bucket, s.remoteKey(key), minio.RemoveObjectOptions{}); err != nil {
		return mapR2ReadError(err, true)
	}
	return nil
}

// Check is a read-only readiness probe. It performs only a bucket HEAD through
// BucketExists and never writes, deletes, lists user data, or logs secrets.
func (s *R2ObjectStore) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return storageUnavailable(err)
	}
	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return mapR2ReadError(err, false)
	}
	if !exists {
		return storageUnavailable(errors.New("knowledge R2 bucket is unavailable"))
	}
	return nil
}

func (s *R2ObjectStore) remoteKey(key string) string {
	if s.prefix == "" {
		return key
	}
	return s.prefix + "/" + key
}

type r2ObjectReader struct {
	object r2Object
}

func (r *r2ObjectReader) Read(p []byte) (int, error) {
	n, err := r.object.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, mapR2ReadError(err, true)
	}
	return n, err
}

func (r *r2ObjectReader) Close() error {
	return r.object.Close()
}

type exactSizeReader struct {
	reader    io.Reader
	remaining int64
	err       error
}

func (r *exactSizeReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if r.remaining == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	read, err := r.reader.Read(p)
	if read > 0 {
		r.remaining -= int64(read)
		if r.remaining == 0 {
			if err == nil {
				var extra [1]byte
				extraRead, extraErr := r.reader.Read(extra[:])
				if extraRead > 0 {
					r.err = errSourceSizeMismatch
					return 0, r.err
				}
				if extraErr != nil && !errors.Is(extraErr, io.EOF) {
					r.err = extraErr
					return 0, extraErr
				}
				return read, nil
			}
			if errors.Is(err, io.EOF) {
				return read, nil
			}
			r.err = err
			return 0, err
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				r.err = io.ErrUnexpectedEOF
				return read, r.err
			}
			r.err = err
			return read, err
		}
		return read, nil
	}
	if err != nil {
		if errors.Is(err, io.EOF) && r.remaining > 0 {
			r.err = io.ErrUnexpectedEOF
			return 0, r.err
		}
		if !errors.Is(err, io.EOF) {
			r.err = err
			return 0, err
		}
		return 0, io.EOF
	}
	return 0, nil
}

func r2ErrorResponse(err error) (minio.ErrorResponse, bool) {
	var value minio.ErrorResponse
	if errors.As(err, &value) && (value.Code != "" || value.StatusCode != 0) {
		return value, true
	}
	var pointer *minio.ErrorResponse
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer, true
	}
	return value, false
}

func mapR2ReadError(err error, missingOK bool) error {
	if err == nil {
		return nil
	}
	if _, ok := ErrorCodeOf(err); ok {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return storageUnavailable(err)
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return newKnowledgeError(CodeStorageIntegrityError, "The source object is incomplete.", err)
	}
	if response, ok := r2ErrorResponse(err); ok && missingOK {
		switch response.Code {
		case minio.NoSuchKey, "NoSuchObject":
			return newKnowledgeError(CodeSourceObjectNotFound, "The source file is missing.", err)
		case "":
			if response.StatusCode == http.StatusNotFound {
				return newKnowledgeError(CodeSourceObjectNotFound, "The source file is missing.", err)
			}
		}
	}
	return storageUnavailable(err)
}

func mapR2WriteError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := ErrorCodeOf(err); ok {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return storageUnavailable(err)
	}
	if errors.Is(err, errSourceSizeMismatch) || errors.Is(err, io.ErrUnexpectedEOF) {
		return newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", err)
	}
	if response, ok := r2ErrorResponse(err); ok {
		switch response.Code {
		case minio.PreconditionFailed, minio.Conflict:
			return newKnowledgeError(CodeStorageIntegrityError, "The source object already exists.", err)
		case minio.EntityTooLarge, minio.InvalidArgument, minio.BadDigest, minio.IncompleteBody:
			return newKnowledgeError(CodeStorageIntegrityError, "The source object could not be stored intact.", err)
		}
		if response.StatusCode == http.StatusPreconditionFailed || response.StatusCode == http.StatusConflict {
			return newKnowledgeError(CodeStorageIntegrityError, "The source object already exists.", err)
		}
	}
	return storageUnavailable(err)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hasDotPrefixSegment(prefix string) bool {
	for _, segment := range strings.Split(prefix, "/") {
		if segment == "." || segment == ".." {
			return true
		}
	}
	return false
}

var (
	_ ObjectStore              = (*R2ObjectStore)(nil)
	_ DeletableObjectStore     = (*R2ObjectStore)(nil)
	_ ObjectStoreHealthChecker = (*R2ObjectStore)(nil)
	_ ObjectStoreHealthChecker = (*FSObjectStore)(nil)
)
