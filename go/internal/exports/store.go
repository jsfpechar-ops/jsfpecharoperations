// Package exports manages durable async export artifacts and their
// pluggable storage backend.
package exports

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ReadSeekCloser is the stream returned by ArtifactStore.Open so HTTP handlers
// can serve artifacts directly with http.ServeContent.
type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}

// ArtifactMeta describes a stored artifact returned by ArtifactStore.Put.
type ArtifactMeta struct {
	Key      string
	ByteSize int64
	SHA256   string
}

// ArtifactStore abstracts durable storage for generated export files.
// LocalDiskStore is the default implementation; S3/R2 can implement this same
// interface without changing jobs, HTTP handlers, or retention logic.
type ArtifactStore interface {
	Put(ctx context.Context, key string, writeFn func(io.Writer) error) (ArtifactMeta, error)
	Open(ctx context.Context, key string) (ReadSeekCloser, int64, time.Time, error)
	Delete(ctx context.Context, key string) error
}

// ErrInvalidKey is returned when a storage key fails path-traversal validation.
var ErrInvalidKey = errors.New("exports: invalid storage key")

// ValidateKey rejects empty keys, path separators, null bytes, and traversal
// segments. Keys must be single safe filenames.
func ValidateKey(key string) error {
	if key == "" || key == "." || key == ".." {
		return ErrInvalidKey
	}
	if strings.ContainsAny(key, "/\\\x00") || strings.Contains(key, "..") {
		return ErrInvalidKey
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return ErrInvalidKey
		}
	}
	return nil
}

// LocalDiskStore stores export artifacts under $UBYHOST_DATA_DIR/exports/
// with 0700 directory permissions, 0600 file permissions, and atomic rename.
type LocalDiskStore struct {
	root string
}

// NewLocalDiskStore creates a LocalDiskStore rooted at <dataDir>/exports.
// It fails closed when dataDir is empty.
func NewLocalDiskStore(dataDir string) (*LocalDiskStore, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("exports: UBYHOST_DATA_DIR is not set")
	}
	return &LocalDiskStore{root: filepath.Clean(filepath.Join(dataDir, "exports"))}, nil
}

func (s *LocalDiskStore) pathFor(key string) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	p := filepath.Clean(filepath.Join(s.root, key))
	if filepath.Dir(p) != s.root {
		return "", ErrInvalidKey
	}
	return p, nil
}

type countingWriter struct {
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// Put streams writeFn into a temporary file in the exports directory, computes
// its byte size and SHA-256 digest on the fly, and atomically renames it into
// place.
func (s *LocalDiskStore) Put(ctx context.Context, key string, writeFn func(io.Writer) error) (ArtifactMeta, error) {
	if err := ctx.Err(); err != nil {
		return ArtifactMeta{}, err
	}
	finalPath, err := s.pathFor(key)
	if err != nil {
		return ArtifactMeta{}, err
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return ArtifactMeta{}, fmt.Errorf("exports: mkdir %s: %w", s.root, err)
	}

	tmp, err := os.CreateTemp(s.root, ".tmp-*")
	if err != nil {
		return ArtifactMeta{}, fmt.Errorf("exports: create temp: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return ArtifactMeta{}, fmt.Errorf("exports: chmod temp: %w", err)
	}

	hasher := sha256.New()
	var cw countingWriter
	mw := io.MultiWriter(tmp, hasher, &cw)
	if err := writeFn(mw); err != nil {
		return ArtifactMeta{}, err
	}
	if err := ctx.Err(); err != nil {
		return ArtifactMeta{}, err
	}
	if err := tmp.Sync(); err != nil {
		return ArtifactMeta{}, fmt.Errorf("exports: sync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return ArtifactMeta{}, fmt.Errorf("exports: close temp: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return ArtifactMeta{}, fmt.Errorf("exports: rename artifact: %w", err)
	}
	cleanup = false
	return ArtifactMeta{
		Key:      key,
		ByteSize: cw.n,
		SHA256:   hex.EncodeToString(hasher.Sum(nil)),
	}, nil
}

// Open opens an artifact for streaming and returns its size and modification time.
func (s *LocalDiskStore) Open(ctx context.Context, key string) (ReadSeekCloser, int64, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, time.Time{}, err
	}
	finalPath, err := s.pathFor(key)
	if err != nil {
		return nil, 0, time.Time{}, err
	}
	f, err := os.Open(finalPath)
	if err != nil {
		return nil, 0, time.Time{}, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, time.Time{}, err
	}
	if fi.IsDir() {
		_ = f.Close()
		return nil, 0, time.Time{}, ErrInvalidKey
	}
	return f, fi.Size(), fi.ModTime(), nil
}

// Delete removes an artifact from disk. Missing files are treated as already deleted.
func (s *LocalDiskStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	finalPath, err := s.pathFor(key)
	if err != nil {
		return err
	}
	err = os.Remove(finalPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
