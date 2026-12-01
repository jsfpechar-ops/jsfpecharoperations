package secure

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"
)

const maxDataKeysCacheEntries = 64

type dataKeysCacheKey struct {
	dataKeys string
	legacy   bool
	secret   string
}

var (
	dataKeysCacheMu sync.RWMutex
	dataKeysCache   = make(map[dataKeysCacheKey]*MultiFernet)
)

func lookupDataKeysCache(key dataKeysCacheKey) *MultiFernet {
	dataKeysCacheMu.RLock()
	mf := dataKeysCache[key]
	dataKeysCacheMu.RUnlock()
	return mf
}

func storeDataKeysCache(key dataKeysCacheKey, mf *MultiFernet) {
	dataKeysCacheMu.Lock()
	if len(dataKeysCache) >= maxDataKeysCacheEntries {
		clear(dataKeysCache)
	}
	dataKeysCache[key] = mf
	dataKeysCacheMu.Unlock()
}

// LoadDataKeys reproduces db._fernet and config.data_keys / legacy_data_key_enabled
// / _load_secret in App/app/config.py (lines 210-300) and App/app/db.py (2216-2260).
// It never creates a file: a missing secret is an error, where Python would mint one.
// Error messages never contain a key or the secret.
func LoadDataKeys(getenv func(string) string) (*MultiFernet, error) {
	rawDataKeys := getenv("UBYHOST_DATA_KEYS")
	legacy := legacyDataKeyEnabled(getenv("UBYHOST_DATA_KEY_LEGACY"))

	var secret string
	if legacy {
		if env := getenv("UBYHOST_SECRET_KEY"); env != "" {
			secret = env
			cacheKey := dataKeysCacheKey{dataKeys: rawDataKeys, legacy: true, secret: secret}
			if mf := lookupDataKeysCache(cacheKey); mf != nil {
				return mf, nil
			}
			if utf8.RuneCountInString(secret) < 32 {
				return nil, errors.New("UBYHOST_SECRET_KEY must contain at least 32 characters.")
			}
		} else {
			// Always read disk-backed secret files fresh so test fixtures that
			// swap temp secret files never hit stale cache entries.
			s, err := loadSecretFromFile(getenv)
			if err != nil {
				return nil, err
			}
			secret = s
			cacheKey := dataKeysCacheKey{dataKeys: rawDataKeys, legacy: true, secret: secret}
			if mf := lookupDataKeysCache(cacheKey); mf != nil {
				return mf, nil
			}
		}
	} else {
		cacheKey := dataKeysCacheKey{dataKeys: rawDataKeys, legacy: false}
		if mf := lookupDataKeysCache(cacheKey); mf != nil {
			return mf, nil
		}
	}

	var keys [][]byte
	for _, part := range strings.Split(rawDataKeys, ",") {
		if p := strings.TrimSpace(part); p != "" {
			keys = append(keys, []byte(p))
		}
	}
	if len(keys) == 0 && !legacy {
		return nil, errors.New("UBYHOST_DATA_KEY_LEGACY=0 needs at least one key in UBYHOST_DATA_KEYS")
	}

	fernets := make([]*Fernet, 0, len(keys)+1)
	for i, k := range keys {
		f, err := NewFernet(k)
		if err != nil {
			return nil, fmt.Errorf("UBYHOST_DATA_KEYS entry %d is not a valid Fernet key", i+1)
		}
		fernets = append(fernets, f)
	}
	if secret != "" {
		f, err := NewFernet(LegacyKey(secret))
		if err != nil {
			return nil, err
		}
		fernets = append(fernets, f)
	}
	mf := &MultiFernet{fernets: fernets}
	storeDataKeysCache(dataKeysCacheKey{dataKeys: rawDataKeys, legacy: legacy, secret: secret}, mf)
	return mf, nil
}

// EncryptString encrypts text with the first key, so a MultiFernet fits
// ubyport.FieldEncrypter.
func (m *MultiFernet) EncryptString(plain string) (string, error) {
	return m.Encrypt([]byte(plain))
}

// legacyDataKeyEnabled is config.legacy_data_key_enabled: on unless the trimmed,
// lower-cased value is one of 0, false, no, off.
func legacyDataKeyEnabled(value string) bool {
	v := strings.TrimSpace(value)
	if len(v) == 0 || len(v) > 5 {
		return true
	}
	switch v {
	case "0", "false", "no", "off":
		return false
	}
	switch strings.ToLower(v) {
	case "0", "false", "no", "off":
		return false
	}
	return true
}

// loadSecret is config._load_secret without the minting: env UBYHOST_SECRET_KEY
// (at least 32 characters), else the first line of $UBYHOST_DATA_DIR/secret_key
// (default dir "data"), stripped, at least 32 characters.
func loadSecret(getenv func(string) string) (string, error) {
	if env := getenv("UBYHOST_SECRET_KEY"); env != "" {
		if utf8.RuneCountInString(env) < 32 {
			return "", errors.New("UBYHOST_SECRET_KEY must contain at least 32 characters.")
		}
		return env, nil
	}
	return loadSecretFromFile(getenv)
}

func loadSecretFromFile(getenv func(string) string) (string, error) {
	dir := getenv("UBYHOST_DATA_DIR")
	if dir == "" {
		dir = "data"
	}
	path := filepath.Join(dir, "secret_key")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("no UBYHOST_SECRET_KEY is set and there is no key file at %s", path)
	}
	stored := strings.TrimSpace(string(raw))
	if utf8.RuneCountInString(stored) < 32 {
		return "", fmt.Errorf("%s is empty or too short", path)
	}
	return stored, nil
}

// LoadSecret exposes loadSecret to the host session reader (go/internal/session).
func LoadSecret(getenv func(string) string) (string, error) {
	return loadSecret(getenv)
}
