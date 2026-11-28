package payments

// QRDataURI is payments.qr_data_uri (App/app/payments.py 162-163): the PNG of
// a payment QR code as a data: URI, for a page that shows it inline. The code
// is the one the QR PNG routes serve (medium error correction, 6 px modules,
// 4-module border). Brief 1543.

import (
	"container/list"
	"encoding/base64"
	"sync"
)

const qrCacheMaxEntries = 512

type qrCacheEntry struct {
	key string
	val string
}

// qrCache is a bounded, concurrency-safe LRU cache for deterministic QR data URIs.
type qrCache struct {
	mu      sync.Mutex
	max     int
	ll      *list.List
	entries map[string]*list.Element
}

func newQRCache(max int) *qrCache {
	return &qrCache{
		max:     max,
		ll:      list.New(),
		entries: make(map[string]*list.Element),
	}
}

func (c *qrCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*qrCacheEntry).val, true
	}
	return "", false
}

func (c *qrCache) put(key, val string) {
	if c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		elem.Value.(*qrCacheEntry).val = val
		c.ll.MoveToFront(elem)
		return
	}
	elem := c.ll.PushFront(&qrCacheEntry{key: key, val: val})
	c.entries[key] = elem
	if c.ll.Len() > c.max {
		oldest := c.ll.Back()
		if oldest != nil {
			c.ll.Remove(oldest)
			delete(c.entries, oldest.Value.(*qrCacheEntry).key)
		}
	}
}

func (c *qrCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

var defaultQRCache = newQRCache(qrCacheMaxEntries)

// QRDataURI returns "data:image/png;base64,..." for the payload.
func QRDataURI(payload string) (string, error) {
	if cached, ok := defaultQRCache.get(payload); ok {
		return cached, nil
	}
	png, err := qrPNGBytes(payload)
	if err != nil {
		return "", err
	}
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	defaultQRCache.put(payload, uri)
	return uri, nil
}
