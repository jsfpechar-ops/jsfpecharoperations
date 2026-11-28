package payments

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestQRDataURI(t *testing.T) {
	uri, err := QRDataURI(qrSPAYD("CZ6508000000192000145399", 6500, "42", "Stay 42"))
	if err != nil || !strings.HasPrefix(uri, "data:image/png;base64,") {
		t.Fatalf("%v %.30s", err, uri)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/png;base64,"))
	if err != nil || !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("not a PNG: %v", err)
	}
	want, _ := qrPNGBytes(qrSPAYD("CZ6508000000192000145399", 6500, "42", "Stay 42"))
	if !bytes.Equal(raw, want) {
		t.Error("must be the same image the PNG routes serve")
	}
	// Second call hits cache and returns identical URI.
	uri2, err := QRDataURI(qrSPAYD("CZ6508000000192000145399", 6500, "42", "Stay 42"))
	if err != nil || uri2 != uri {
		t.Fatalf("cache hit mismatch: %v %v", err, uri2 == uri)
	}
}

func TestQRCacheHitAndEviction(t *testing.T) {
	c := newQRCache(2)
	c.put("k1", "v1")
	c.put("k2", "v2")
	if v, ok := c.get("k1"); !ok || v != "v1" {
		t.Fatalf("get(k1) = %q, %v; want v1, true", v, ok)
	}
	// k1 was promoted to MRU, so inserting k3 must evict k2.
	c.put("k3", "v3")
	if c.len() != 2 {
		t.Fatalf("len = %d, want 2", c.len())
	}
	if _, ok := c.get("k2"); ok {
		t.Fatal("expected k2 to be evicted")
	}
	if v, ok := c.get("k1"); !ok || v != "v1" {
		t.Fatalf("get(k1) after eviction = %q, %v", v, ok)
	}
	if v, ok := c.get("k3"); !ok || v != "v3" {
		t.Fatalf("get(k3) after eviction = %q, %v", v, ok)
	}
}

func TestQRDataURICacheConcurrency(t *testing.T) {
	const workers = 16
	const payloads = 32
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < payloads; i++ {
				p := qrSPAYD("CZ6508000000192000145399", int64(100+i), fmt.Sprintf("%d", i), "Stay")
				uri, err := QRDataURI(p)
				if err != nil || !strings.HasPrefix(uri, "data:image/png;base64,") {
					t.Errorf("worker %d payload %d failed: %v", id, i, err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	if n := defaultQRCache.len(); n > qrCacheMaxEntries {
		t.Fatalf("cache len %d exceeds max %d", n, qrCacheMaxEntries)
	}
}
