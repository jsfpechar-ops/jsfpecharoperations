package exports

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestValidateKey(t *testing.T) {
	t.Parallel()
	good := []string{"workspace-1-2.zip", "a.zip", "export_2026-11-28.zip"}
	for _, k := range good {
		if err := ValidateKey(k); err != nil {
			t.Errorf("ValidateKey(%q) = %v, want nil", k, err)
		}
	}
	bad := []string{
		"", ".", "..", "../secret.zip", "a/../b.zip", "dir/file.zip",
		`dir\file.zip`, "bad\x00key.zip", "/abs/path.zip", "space key.zip",
	}
	for _, k := range bad {
		if err := ValidateKey(k); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ValidateKey(%q) = %v, want ErrInvalidKey", k, err)
		}
	}
}

func TestLocalDiskStoreRequiresDataDir(t *testing.T) {
	t.Parallel()
	if _, err := NewLocalDiskStore(""); err == nil {
		t.Fatal("expected error when dataDir is empty")
	}
}

func TestLocalDiskStorePutOpenDelete(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewLocalDiskStore(dir)
	if err != nil {
		t.Fatalf("NewLocalDiskStore: %v", err)
	}

	payload := []byte("PK\x03\x04hello-workspace-zip-content")
	wantHash := sha256.Sum256(payload)

	meta, err := store.Put(t.Context(), "workspace-7-1.zip", func(w io.Writer) error {
		_, err := w.Write(payload)
		return err
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if meta.Key != "workspace-7-1.zip" {
		t.Errorf("meta.Key = %q", meta.Key)
	}
	if meta.ByteSize != int64(len(payload)) {
		t.Errorf("meta.ByteSize = %d, want %d", meta.ByteSize, len(payload))
	}
	if meta.SHA256 != hex.EncodeToString(wantHash[:]) {
		t.Errorf("meta.SHA256 = %q, want %x", meta.SHA256, wantHash)
	}

	// Verify directory 0700 and file 0600 permissions, and no temp files left behind.
	exportDir := filepath.Join(dir, "exports")
	di, err := os.Stat(exportDir)
	if err != nil {
		t.Fatalf("Stat exports dir: %v", err)
	}
	if perm := di.Mode().Perm(); perm != 0o700 {
		t.Errorf("exports dir perm = %o, want 0700", perm)
	}
	fi, err := os.Stat(filepath.Join(exportDir, "workspace-7-1.zip"))
	if err != nil {
		t.Fatalf("Stat artifact: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("artifact perm = %o, want 0600", perm)
	}

	// Open and read back.
	rc, size, modTime, err := store.Open(t.Context(), "workspace-7-1.zip")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if size != int64(len(payload)) {
		t.Errorf("Open size = %d, want %d", size, len(payload))
	}
	if modTime.IsZero() {
		t.Error("Open modTime is zero")
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("Open content mismatch: got %q, want %q", got, payload)
	}

	// Delete removes the file and is idempotent on repeat.
	if err := store.Delete(t.Context(), "workspace-7-1.zip"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, _, _, err := store.Open(t.Context(), "workspace-7-1.zip"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Open after Delete = %v, want os.ErrNotExist", err)
	}
	if err := store.Delete(t.Context(), "workspace-7-1.zip"); err != nil {
		t.Errorf("second Delete = %v, want nil", err)
	}
}

func TestLocalDiskStoreAtomicOnWriteError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := NewLocalDiskStore(dir)
	if err != nil {
		t.Fatalf("NewLocalDiskStore: %v", err)
	}

	boom := errors.New("write failed")
	_, err = store.Put(t.Context(), "workspace-1-9.zip", func(w io.Writer) error {
		_, _ = w.Write([]byte("partial"))
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Put error = %v, want boom", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "exports"))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("leftover files after failed Put: %v", entries)
	}
}

func TestStateMachineTransitions(t *testing.T) {
	t.Parallel()
	allowed := [][2]string{
		{"", StatusQueued},
		{StatusQueued, StatusRunning},
		{StatusQueued, StatusDeleted},
		{StatusRunning, StatusRunning},
		{StatusRunning, StatusReady},
		{StatusRunning, StatusFailed},
		{StatusRunning, StatusDeleted},
		{StatusReady, StatusExpired},
		{StatusReady, StatusDeleted},
		{StatusFailed, StatusDeleted},
		{StatusExpired, StatusDeleted},
	}
	for _, pair := range allowed {
		if !CanTransition(pair[0], pair[1]) {
			t.Errorf("CanTransition(%q, %q) = false, want true", pair[0], pair[1])
		}
	}
	disallowed := [][2]string{
		{StatusReady, StatusQueued},
		{StatusReady, StatusRunning},
		{StatusFailed, StatusReady},
		{StatusExpired, StatusReady},
		{StatusDeleted, StatusReady},
		{StatusDeleted, StatusQueued},
	}
	for _, pair := range disallowed {
		if CanTransition(pair[0], pair[1]) {
			t.Errorf("CanTransition(%q, %q) = true, want false", pair[0], pair[1])
		}
	}
}
