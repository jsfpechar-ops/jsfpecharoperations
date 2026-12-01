package secure

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

func TestFernetConcurrentEncryptDecrypt(t *testing.T) {
	k1, k2 := []byte(dkKey(21)), []byte(dkKey(22))
	mf, err := NewMultiFernet(k1, k2)
	if err != nil {
		t.Fatal(err)
	}
	f2, err := NewFernet(k2)
	if err != nil {
		t.Fatal(err)
	}
	legacyTok, err := f2.Encrypt([]byte("legacy-concurrent"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			msg := []byte("guest-payload-" + string(rune('A'+id)))
			for i := 0; i < 50; i++ {
				tok, err := mf.Encrypt(msg)
				if err != nil {
					t.Errorf("encrypt: %v", err)
					return
				}
				got, err := mf.Decrypt(tok, time.Minute, now)
				if err != nil || !bytes.Equal(got, msg) {
					t.Errorf("decrypt: got %q, err %v", got, err)
					return
				}
				gotLegacy, err := mf.Decrypt(legacyTok, time.Minute, now)
				if err != nil || string(gotLegacy) != "legacy-concurrent" {
					t.Errorf("legacy decrypt: got %q, err %v", gotLegacy, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestFernetNilBlockFallback(t *testing.T) {
	raw := bytes.Repeat([]byte{0x42}, 32)
	f := &Fernet{sign: raw[:16], enc: raw[16:]}
	iv := bytes.Repeat([]byte{0x11}, 16)
	now := time.Unix(1700000000, 0)
	tok, err := f.EncryptAt([]byte("fallback-ok"), now, iv)
	if err != nil {
		t.Fatalf("EncryptAt: %v", err)
	}
	got, err := f.Decrypt(tok, 0, now)
	if err != nil || string(got) != "fallback-ok" {
		t.Fatalf("Decrypt: got %q, err %v", got, err)
	}
}

func BenchmarkFernetDecryptSmall(b *testing.B) {
	key := dkKey(7)
	f, err := NewFernet([]byte(key))
	if err != nil {
		b.Fatal(err)
	}
	tok, err := f.Encrypt([]byte("NOVAKOVA"))
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.Decrypt(tok, 0, now); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFernetDecrypt16KB(b *testing.B) {
	key := dkKey(8)
	f, err := NewFernet([]byte(key))
	if err != nil {
		b.Fatal(err)
	}
	tok, err := f.Encrypt(bytes.Repeat([]byte("A"), 16*1024))
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.Decrypt(tok, 0, now); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFernetEncryptSmall(b *testing.B) {
	key := dkKey(9)
	f, err := NewFernet([]byte(key))
	if err != nil {
		b.Fatal(err)
	}
	plain := []byte("NOVAKOVA")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.Encrypt(plain); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMultiFernetDecryptSecondKey(b *testing.B) {
	k1, k2 := []byte(dkKey(10)), []byte(dkKey(11))
	mf, err := NewMultiFernet(k1, k2)
	if err != nil {
		b.Fatal(err)
	}
	f2, err := NewFernet(k2)
	if err != nil {
		b.Fatal(err)
	}
	tok, err := f2.Encrypt([]byte("NOVAKOVA"))
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mf.Decrypt(tok, 0, now); err != nil {
			b.Fatal(err)
		}
	}
}
