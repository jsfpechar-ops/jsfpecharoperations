package secure

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const dkSecret = "0123456789abcdef0123456789abcdef-test"

// dkKey returns a valid urlsafe Fernet key made from one repeated byte.
func dkKey(b byte) string {
	return base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

// dkEnv returns a getenv that reads only from m.
func dkEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// dkToken encrypts plain under a single-key MultiFernet built from key.
func dkToken(t *testing.T, key []byte, plain string) string {
	t.Helper()
	mf, err := NewMultiFernet(key)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := mf.EncryptString(plain)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func dkDecrypt(t *testing.T, mf *MultiFernet, tok string) string {
	t.Helper()
	raw, err := mf.Decrypt(tok, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestDataKeysOnlyLegacyOff(t *testing.T) {
	key := dkKey(1)
	mf, err := LoadDataKeys(dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":       key,
		"UBYHOST_DATA_KEY_LEGACY": "0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	tok := dkToken(t, []byte(key), "hello")
	if got := dkDecrypt(t, mf, tok); got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestDataKeysWithLegacySecret(t *testing.T) {
	key := dkKey(2)
	mf, err := LoadDataKeys(dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":  key,
		"UBYHOST_SECRET_KEY": dkSecret,
	}))
	if err != nil {
		t.Fatal(err)
	}
	legacyTok := dkToken(t, LegacyKey(dkSecret), "old value")
	if got := dkDecrypt(t, mf, legacyTok); got != "old value" {
		t.Fatalf("legacy token: got %q", got)
	}
	newTok := dkToken(t, []byte(key), "new value")
	if got := dkDecrypt(t, mf, newTok); got != "new value" {
		t.Fatalf("new token: got %q", got)
	}
}

func TestDataKeysSecretFromFileTrimmed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret_key"), []byte("  "+dkSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mf, err := LoadDataKeys(dkEnv(map[string]string{"UBYHOST_DATA_DIR": dir}))
	if err != nil {
		t.Fatal(err)
	}
	tok := dkToken(t, LegacyKey(dkSecret), "from file")
	if got := dkDecrypt(t, mf, tok); got != "from file" {
		t.Fatalf("got %q", got)
	}
}

func TestDataKeysNoKeysLegacyOffIsError(t *testing.T) {
	_, err := LoadDataKeys(dkEnv(map[string]string{
		"UBYHOST_SECRET_KEY":      dkSecret,
		"UBYHOST_DATA_KEY_LEGACY": "off",
	}))
	if err == nil {
		t.Fatal("want error")
	}
}

func TestDataKeysShortSecretIsError(t *testing.T) {
	_, err := LoadDataKeys(dkEnv(map[string]string{"UBYHOST_SECRET_KEY": "too-short"}))
	if err == nil {
		t.Fatal("want error")
	}
}

func TestDataKeysMissingFileIsErrorAndNotCreated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret_key")
	_, err := LoadDataKeys(dkEnv(map[string]string{"UBYHOST_DATA_DIR": dir}))
	if err == nil {
		t.Fatal("want error")
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("secret file was created or stat failed: %v", statErr)
	}
}

func TestDataKeysMalformedSecondKey(t *testing.T) {
	bad := "not-a-valid-key-SECRETVALUE"
	_, err := LoadDataKeys(dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":       dkKey(3) + "," + bad,
		"UBYHOST_DATA_KEY_LEGACY": "0",
	}))
	if err == nil {
		t.Fatal("want error")
	}
	if err.Error() != "UBYHOST_DATA_KEYS entry 2 is not a valid Fernet key" {
		t.Fatalf("got %q", err.Error())
	}
	if strings.Contains(err.Error(), "SECRETVALUE") {
		t.Fatal("error leaks the key value")
	}
}

func TestDataKeysOffWithSpacesCountsAsOff(t *testing.T) {
	// No secret and no data dir: the secret must not be read when legacy is off.
	mf, err := LoadDataKeys(dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":       dkKey(4),
		"UBYHOST_DATA_KEY_LEGACY": "OFF ",
		"UBYHOST_DATA_DIR":        filepath.Join(t.TempDir(), "absent"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(mf.fernets); got != 1 {
		t.Fatalf("want 1 key, got %d", got)
	}
}

func TestLoadDataKeysCacheHitAndIsolation(t *testing.T) {
	key1, key2 := dkKey(31), dkKey(32)
	env1 := dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":  key1,
		"UBYHOST_SECRET_KEY": dkSecret,
	})
	mf1, err := LoadDataKeys(env1)
	if err != nil {
		t.Fatal(err)
	}
	mf2, err := LoadDataKeys(env1)
	if err != nil {
		t.Fatal(err)
	}
	if mf1 != mf2 {
		t.Fatal("expected cached *MultiFernet pointer on identical env")
	}

	// Changing keys, legacy flag, or secret must produce distinct MultiFernet instances.
	mfOtherKey, err := LoadDataKeys(dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":  key2,
		"UBYHOST_SECRET_KEY": dkSecret,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if mfOtherKey == mf1 {
		t.Fatal("different UBYHOST_DATA_KEYS returned same cached pointer")
	}
	mfLegacyOff1, err := LoadDataKeys(dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":       key1,
		"UBYHOST_DATA_KEY_LEGACY": "0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	mfLegacyOff2, err := LoadDataKeys(dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":       key1,
		"UBYHOST_DATA_KEY_LEGACY": "off",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if mfLegacyOff1 != mfLegacyOff2 {
		t.Fatal("expected cached *MultiFernet when legacy is off via equivalent values")
	}
	if mfLegacyOff1 == mf1 || len(mfLegacyOff1.fernets) != 1 {
		t.Fatalf("legacy-off entry collided with legacy-on entry (len=%d)", len(mfLegacyOff1.fernets))
	}
}

func TestLoadDataKeysSecretFileSwapNotStale(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret_key")
	env := dkEnv(map[string]string{"UBYHOST_DATA_DIR": dir})

	secret1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-file-1"
	secret2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb-file-2"

	if err := os.WriteFile(path, []byte(secret1+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mf1, err := LoadDataKeys(env)
	if err != nil {
		t.Fatal(err)
	}
	tok1 := dkToken(t, LegacyKey(secret1), "one")
	if got := dkDecrypt(t, mf1, tok1); got != "one" {
		t.Fatalf("secret1: got %q", got)
	}

	// Overwrite the secret file on disk: LoadDataKeys must observe the new secret.
	if err := os.WriteFile(path, []byte(secret2+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mf2, err := LoadDataKeys(env)
	if err != nil {
		t.Fatal(err)
	}
	tok2 := dkToken(t, LegacyKey(secret2), "two")
	if got := dkDecrypt(t, mf2, tok2); got != "two" {
		t.Fatalf("secret2: got %q", got)
	}
	if _, err := mf2.Decrypt(tok1, 0, time.Now()); err == nil {
		t.Fatal("stale secret1 key still accepted after secret file swap")
	}

	// Remove the secret file: LoadDataKeys must return an error, never a cached entry.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDataKeys(env); err == nil {
		t.Fatal("expected error after removing secret file")
	}
}

func TestLoadDataKeysCacheBoundedAndConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(base int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				sec := fmt.Sprintf("secret-bounded-concurrent-%02d-%02d-0123456789", base, i)
				mf, err := LoadDataKeys(dkEnv(map[string]string{
					"UBYHOST_SECRET_KEY": sec,
				}))
				if err != nil {
					t.Errorf("LoadDataKeys: %v", err)
					return
				}
				tok, err := mf.EncryptString("ok")
				if err != nil {
					t.Errorf("EncryptString: %v", err)
					return
				}
				if pt, err := mf.Decrypt(tok, 0, time.Now()); err != nil || string(pt) != "ok" {
					t.Errorf("Decrypt: got %q, err %v", pt, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	dataKeysCacheMu.RLock()
	size := len(dataKeysCache)
	dataKeysCacheMu.RUnlock()
	if size > maxDataKeysCacheEntries {
		t.Fatalf("cache exceeded bound: got %d, max %d", size, maxDataKeysCacheEntries)
	}
}

func BenchmarkLoadDataKeysEnv(b *testing.B) {
	env := dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":  dkKey(1) + "," + dkKey(2),
		"UBYHOST_SECRET_KEY": dkSecret,
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := LoadDataKeys(env); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoadDataKeysLegacyOff(b *testing.B) {
	env := dkEnv(map[string]string{
		"UBYHOST_DATA_KEYS":       dkKey(1),
		"UBYHOST_DATA_KEY_LEGACY": "0",
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := LoadDataKeys(env); err != nil {
			b.Fatal(err)
		}
	}
}
