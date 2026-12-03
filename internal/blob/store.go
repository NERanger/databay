package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrInvalidDigest  = errors.New("invalid sha256 digest")
	ErrDigestMismatch = errors.New("sha256 digest mismatch")
	ErrNotFound       = errors.New("blob not found")
)

// Store persists immutable content-addressed blobs keyed by lowercase hex SHA-256.
type Store interface {
	Exists(digest string) (bool, error)
	Stat(digest string) (int64, error)
	Open(digest string) (*os.File, error)
	PutFromFile(srcPath, expectedSHA256 string) (digest string, size int64, err error)
	PutReader(r io.Reader, expectedSHA256 string) (digest string, size int64, err error)
	Path(digest string) (string, error)
}

// LocalStore stores immutable blobs under <root>/blobs/sha256/<aa>/<bb>/<digest>.
type LocalStore struct {
	root   string
	tmpDir string
}

// NewLocalStore initializes a LocalStore rooted at dataDir.
func NewLocalStore(dataDir string) (*LocalStore, error) {
	root := filepath.Join(dataDir, "blobs", "sha256")
	tmpDir := filepath.Join(dataDir, "blobs", ".tmp")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create blob root: %w", err)
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("create blob tmp dir: %w", err)
	}
	return &LocalStore{root: root, tmpDir: tmpDir}, nil
}

// ValidateDigest verifies that d is exactly 64 lowercase hex characters.
func ValidateDigest(d string) error {
	if len(d) != 64 {
		return ErrInvalidDigest
	}
	for i := 0; i < len(d); i++ {
		c := d[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ErrInvalidDigest
		}
	}
	return nil
}

// Path returns the validated filesystem path for digest.
func (s *LocalStore) Path(digest string) (string, error) {
	if err := ValidateDigest(digest); err != nil {
		return "", err
	}
	return filepath.Join(s.root, digest[0:2], digest[2:4], digest), nil
}

// Exists checks whether digest is stored locally.
func (s *LocalStore) Exists(digest string) (bool, error) {
	p, err := s.Path(digest)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(p)
	if err == nil {
		return !info.IsDir(), nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// Stat returns the size in bytes of a stored blob or ErrNotFound.
func (s *LocalStore) Stat(digest string) (int64, error) {
	p, err := s.Path(digest)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return info.Size(), nil
}

// Open opens a stored blob read-only or returns ErrNotFound.
func (s *LocalStore) Open(digest string) (*os.File, error) {
	p, err := s.Path(digest)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return f, nil
}

// PutFromFile copies srcPath into content-addressed storage, verifying expectedSHA256 if non-empty.
func (s *LocalStore) PutFromFile(srcPath, expectedSHA256 string) (string, int64, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	return s.PutReader(f, expectedSHA256)
}

// PutReader streams r into a temp file, hashes it, verifies expectedSHA256 if provided,
// and atomically renames it into the blob directory.
func (s *LocalStore) PutReader(r io.Reader, expectedSHA256 string) (string, int64, error) {
	expected := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if expected != "" {
		if err := ValidateDigest(expected); err != nil {
			return "", 0, err
		}
	}

	tmp, err := os.CreateTemp(s.tmpDir, "blob-*")
	if err != nil {
		return "", 0, fmt.Errorf("create temp blob: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), r)
	if err != nil {
		return "", 0, fmt.Errorf("stream blob: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return "", 0, fmt.Errorf("sync temp blob: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", 0, fmt.Errorf("close temp blob: %w", err)
	}

	actual := hex.EncodeToString(h.Sum(nil))
	if expected != "" && actual != expected {
		return "", 0, fmt.Errorf("%w: expected %s, got %s", ErrDigestMismatch, expected, actual)
	}

	dst, err := s.Path(actual)
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", 0, fmt.Errorf("create blob subdir: %w", err)
	}

	// Content-addressed blobs are immutable; skip overwrite if already present.
	if info, statErr := os.Stat(dst); statErr == nil && !info.IsDir() {
		return actual, info.Size(), nil
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return "", 0, fmt.Errorf("commit blob: %w", err)
	}
	cleanup = false
	return actual, n, nil
}

// HashFile computes the lowercase hex SHA-256 digest and byte size of path.
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
