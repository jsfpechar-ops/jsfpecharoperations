// Package secure reproduces the Python app's secrets byte for byte: Fernet and
// MultiFernet (data at rest), itsdangerous URLSafeTimedSerializer (cookies) and
// the HMAC-SHA256 digests. Standard library only.
package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"sync"
	"time"
)

const (
	fernetVersion   = 0x80
	fernetClockSkew = 60
	fernetMinLen    = 1 + 8 + aes.BlockSize + aes.BlockSize + sha256.Size
)

// ErrInvalidToken is returned for any token that does not decrypt or verify.
var ErrInvalidToken = errors.New("secure: invalid token")

// ErrTokenExpired is returned when a Fernet token is older than its ttl.
var ErrTokenExpired = errors.New("secure: token expired")

// LegacyKey returns the Fernet key the app derived from its session secret:
// urlsafe-base64(SHA-256(secret)), as text.
func LegacyKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	out := make([]byte, base64.URLEncoding.EncodedLen(len(sum)))
	base64.URLEncoding.Encode(out, sum[:])
	return out
}

// Fernet is one key: bytes 0-15 sign, bytes 16-31 encrypt.
type Fernet struct {
	sign     []byte
	enc      []byte
	block    cipher.Block
	hmacPool sync.Pool
}

// NewFernet parses a urlsafe-base64 Fernet key (32 bytes once decoded).
func NewFernet(key []byte) (*Fernet, error) {
	raw, err := base64.URLEncoding.DecodeString(string(key))
	if err != nil || len(raw) != 32 {
		return nil, ErrInvalidToken
	}
	block, err := aes.NewCipher(raw[16:])
	if err != nil {
		return nil, err
	}
	return &Fernet{sign: raw[:16], enc: raw[16:], block: block}, nil
}

func (f *Fernet) cipherBlock() (cipher.Block, error) {
	if f.block != nil {
		return f.block, nil
	}
	return aes.NewCipher(f.enc)
}

func (f *Fernet) getHMAC() hash.Hash {
	if pooled := f.hmacPool.Get(); pooled != nil {
		h := pooled.(hash.Hash)
		h.Reset()
		return h
	}
	return hmac.New(sha256.New, f.sign)
}

// Encrypt encrypts with the current time and a random IV.
func (f *Fernet) Encrypt(data []byte) (string, error) {
	var iv [aes.BlockSize]byte
	if _, err := io.ReadFull(rand.Reader, iv[:]); err != nil {
		return "", err
	}
	return f.EncryptAt(data, time.Now(), iv[:])
}

// EncryptAt encrypts with an injected time and IV (tests and fixtures only).
func (f *Fernet) EncryptAt(data []byte, now time.Time, iv []byte) (string, error) {
	if len(iv) != aes.BlockSize {
		return "", ErrInvalidToken
	}
	block, err := f.cipherBlock()
	if err != nil {
		return "", err
	}
	pad := aes.BlockSize - len(data)%aes.BlockSize
	paddedLen := len(data) + pad
	msg := make([]byte, 1+8+aes.BlockSize+paddedLen, 1+8+aes.BlockSize+paddedLen+sha256.Size)
	msg[0] = fernetVersion
	binary.BigEndian.PutUint64(msg[1:9], uint64(now.Unix()))
	copy(msg[9:9+aes.BlockSize], iv)
	ct := msg[9+aes.BlockSize:]
	copy(ct, data)
	for i := len(data); i < paddedLen; i++ {
		ct[i] = byte(pad)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, ct)

	mac := f.getHMAC()
	mac.Write(msg)
	msg = mac.Sum(msg)
	f.hmacPool.Put(mac)
	return base64.URLEncoding.EncodeToString(msg), nil
}

func decodeFernetToken(token string) ([]byte, error) {
	raw, err := base64.URLEncoding.DecodeString(token)
	if err != nil || len(raw) < fernetMinLen || raw[0] != fernetVersion {
		return nil, ErrInvalidToken
	}
	return raw, nil
}

// Decrypt verifies and decrypts a token. A ttl of 0 means no age limit.
func (f *Fernet) Decrypt(token string, ttl time.Duration, now time.Time) ([]byte, error) {
	raw, err := decodeFernetToken(token)
	if err != nil {
		return nil, err
	}
	return f.decryptRaw(raw, ttl, now)
}

// decryptRaw verifies raw and decrypts ciphertext in-place once the MAC passes.
func (f *Fernet) decryptRaw(raw []byte, ttl time.Duration, now time.Time) ([]byte, error) {
	body, mac := raw[:len(raw)-sha256.Size], raw[len(raw)-sha256.Size:]
	check := f.getHMAC()
	check.Write(body)
	var expected [sha256.Size]byte
	ok := hmac.Equal(check.Sum(expected[:0]), mac)
	f.hmacPool.Put(check)
	if !ok {
		return nil, ErrInvalidToken
	}
	ts := int64(binary.BigEndian.Uint64(raw[1:9]))
	if ttl > 0 {
		if ts+int64(ttl/time.Second) < now.Unix() {
			return nil, ErrTokenExpired
		}
		if ts > now.Unix()+fernetClockSkew {
			return nil, ErrInvalidToken
		}
	}
	iv := raw[9 : 9+aes.BlockSize]
	ct := raw[9+aes.BlockSize : len(raw)-sha256.Size]
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return nil, ErrInvalidToken
	}
	block, err := f.cipherBlock()
	if err != nil {
		return nil, err
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(ct, ct)
	n := int(ct[len(ct)-1])
	if n < 1 || n > aes.BlockSize {
		return nil, ErrInvalidToken
	}
	for _, b := range ct[len(ct)-n:] {
		if int(b) != n {
			return nil, ErrInvalidToken
		}
	}
	end := len(ct) - n
	return ct[:end:end], nil
}

// MultiFernet tries keys in order on decrypt and encrypts with the first.
type MultiFernet struct {
	fernets []*Fernet
}

// NewMultiFernet builds a MultiFernet from keys in the order the app uses.
func NewMultiFernet(keys ...[]byte) (*MultiFernet, error) {
	if len(keys) == 0 {
		return nil, ErrInvalidToken
	}
	m := &MultiFernet{}
	for _, k := range keys {
		f, err := NewFernet(k)
		if err != nil {
			return nil, err
		}
		m.fernets = append(m.fernets, f)
	}
	return m, nil
}

// Encrypt encrypts with the first key, at the current time.
func (m *MultiFernet) Encrypt(data []byte) (string, error) {
	return m.fernets[0].Encrypt(data)
}

// EncryptAt encrypts with the first key, at an injected time and IV.
func (m *MultiFernet) EncryptAt(data []byte, now time.Time, iv []byte) (string, error) {
	return m.fernets[0].EncryptAt(data, now, iv)
}

// Decrypt returns the plaintext from the first key that verifies the token.
func (m *MultiFernet) Decrypt(token string, ttl time.Duration, now time.Time) ([]byte, error) {
	raw, err := decodeFernetToken(token)
	if err != nil {
		return nil, ErrInvalidToken
	}
	for _, f := range m.fernets {
		if pt, err := f.decryptRaw(raw, ttl, now); err == nil {
			return pt, nil
		}
	}
	return nil, ErrInvalidToken
}
