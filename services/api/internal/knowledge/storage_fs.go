package knowledge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// FSObjectStore is the v1 local filesystem adapter. It never derives a path
// from an upload filename and never includes its root in returned errors.
type FSObjectStore struct {
	root string
}

func NewFSObjectStore(root string) (*FSObjectStore, error) {
	root = strings.TrimSpace(root)
	if root == "" || !filepath.IsAbs(root) {
		return nil, errors.New("knowledge storage root must be an absolute path")
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", err)
	}
	if err := os.Chmod(root, 0o750); err != nil {
		return nil, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", err)
	}
	if !info.IsDir() {
		return nil, errors.New("knowledge storage root must be a directory")
	}
	probe, err := os.CreateTemp(root, ".ready-*")
	if err != nil {
		return nil, newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", err)
	}
	probeName := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probeName)
	return &FSObjectStore{root: root}, nil
}

func (s *FSObjectStore) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if err := ctx.Err(); err != nil {
		return storageUnavailable(err)
	}
	if err := ValidateObjectKey(key); err != nil {
		return err
	}
	if r == nil || size < 0 || strings.TrimSpace(contentType) == "" {
		return newKnowledgeError(CodeStorageIntegrityError, "The source metadata is invalid.", nil)
	}
	target, err := s.path(key)
	if err != nil {
		return err
	}
	directory := filepath.Dir(target)
	if err := os.MkdirAll(directory, 0o750); err != nil {
		return storageUnavailable(err)
	}

	temp, err := os.CreateTemp(directory, ".upload-*")
	if err != nil {
		return storageUnavailable(err)
	}
	tempName := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}
	if err := temp.Chmod(0o640); err != nil {
		cleanup()
		return storageUnavailable(err)
	}

	written, copyErr := copyWithContext(ctx, temp, r, size)
	if copyErr != nil || written != size {
		cleanup()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return storageUnavailable(ctxErr)
		}
		if errors.Is(copyErr, io.ErrUnexpectedEOF) || errors.Is(copyErr, errSourceSizeMismatch) || written != size {
			return newKnowledgeError(CodeStorageIntegrityError, "The source size did not match its metadata.", copyErr)
		}
		return storageUnavailable(copyErr)
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return storageUnavailable(err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return storageUnavailable(err)
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(tempName)
		return storageUnavailable(err)
	}
	// Linking a fully synced inode is an atomic no-replace publication because
	// the temporary file and target are in the same directory/filesystem.
	if err := os.Link(tempName, target); err != nil {
		_ = os.Remove(tempName)
		if errors.Is(err, os.ErrExist) {
			return newKnowledgeError(CodeStorageIntegrityError, "The source object already exists.", nil)
		}
		return storageUnavailable(err)
	}
	if err := os.Remove(tempName); err != nil {
		return storageUnavailable(err)
	}
	if dir, err := os.Open(directory); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func (s *FSObjectStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, storageUnavailable(err)
	}
	if err := ValidateObjectKey(key); err != nil {
		return nil, 0, err
	}
	target, err := s.path(key)
	if err != nil {
		return nil, 0, err
	}
	file, err := os.Open(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, newKnowledgeError(CodeSourceObjectNotFound, "The source file is missing.", err)
	}
	if err != nil {
		return nil, 0, storageUnavailable(err)
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, 0, newKnowledgeError(CodeStorageIntegrityError, "The source object is not a regular file.", err)
	}
	return file, info.Size(), nil
}

func (s *FSObjectStore) Stat(ctx context.Context, key string) (ObjectStat, error) {
	if err := ctx.Err(); err != nil {
		return ObjectStat{}, storageUnavailable(err)
	}
	if err := ValidateObjectKey(key); err != nil {
		return ObjectStat{}, err
	}
	target, err := s.path(key)
	if err != nil {
		return ObjectStat{}, err
	}
	info, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return ObjectStat{}, newKnowledgeError(CodeSourceObjectNotFound, "The source file is missing.", err)
	}
	if err != nil {
		return ObjectStat{}, storageUnavailable(err)
	}
	if !info.Mode().IsRegular() {
		return ObjectStat{}, newKnowledgeError(CodeStorageIntegrityError, "The source object is not a regular file.", nil)
	}
	return ObjectStat{Key: key, Size: info.Size(), ModifiedTime: info.ModTime(), Mode: info.Mode()}, nil
}

func (s *FSObjectStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return storageUnavailable(err)
	}
	if err := ValidateObjectKey(key); err != nil {
		return err
	}
	target, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(target); errors.Is(err, os.ErrNotExist) {
		return newKnowledgeError(CodeSourceObjectNotFound, "The source file is missing.", err)
	} else if err != nil {
		return storageUnavailable(err)
	}
	return nil
}

// Check verifies the configured storage directory is still present without
// writing or exposing the root path.
func (s *FSObjectStore) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return storageUnavailable(err)
	}
	info, err := os.Stat(s.root)
	if err != nil {
		return storageUnavailable(err)
	}
	if !info.IsDir() {
		return storageUnavailable(errors.New("knowledge storage root is not a directory"))
	}
	return nil
}

func (s *FSObjectStore) path(key string) (string, error) {
	if err := ValidateObjectKey(key); err != nil {
		return "", err
	}
	return filepath.Join(s.root, filepath.FromSlash(key)), nil
}

func copyWithContext(ctx context.Context, destination io.Writer, source io.Reader, size int64) (int64, error) {
	buffer := make([]byte, 64*1024)
	var written int64
	for written < size {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		remaining := size - written
		limit := int64(len(buffer))
		if remaining < limit {
			limit = remaining
		}
		read, readErr := source.Read(buffer[:limit])
		if read > 0 {
			count, writeErr := destination.Write(buffer[:read])
			written += int64(count)
			if writeErr != nil {
				return written, writeErr
			}
			if count != read {
				return written, io.ErrShortWrite
			}
		} else if readErr == nil {
			return written, io.ErrNoProgress
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return written, io.ErrUnexpectedEOF
			}
			return written, readErr
		}
	}
	var extra [1]byte
	read, err := source.Read(extra[:])
	if read > 0 {
		return written, errSourceSizeMismatch
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return written, err
	}
	return written, nil
}

var errSourceSizeMismatch = fmt.Errorf("source exceeds declared size")

func storageUnavailable(cause error) error {
	return newKnowledgeError(CodeStorageUnavailable, "Knowledge storage is unavailable.", cause)
}
