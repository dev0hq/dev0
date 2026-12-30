package githost

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

type cachedResp struct {
	key       string
	accountID string
	etag      string
	body      []byte
	headers   http.Header
	expiresAt time.Time
}

func cloneCachedPaginationHeaders(src http.Header) http.Header {
	if len(src) == 0 {
		return nil
	}
	var out http.Header
	for _, name := range []string{"X-Next-Page", "Link", "X-Ms-Continuationtoken"} {
		if val := strings.TrimSpace(src.Get(name)); val != "" {
			if out == nil {
				out = make(http.Header, 2)
			}
			out.Set(name, val)
		}
	}
	return out
}

type boundedETagCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int
	ttl        time.Duration
	totalBytes int
	entries    map[string]*list.Element
	order      *list.List // front = most recently used, back = least recently used
	now        func() time.Time
}

func newBoundedETagCache(maxEntries, maxBytes int, ttl time.Duration) *boundedETagCache {
	return &boundedETagCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ttl:        ttl,
		entries:    make(map[string]*list.Element),
		order:      list.New(),
		now:        time.Now,
	}
}

func etagCacheKey(accountID, reqURL string) string {
	return accountID + "\x00" + reqURL
}

func (c *boundedETagCache) removeElementLocked(el *list.Element) {
	entry := el.Value.(*cachedResp)
	delete(c.entries, entry.key)
	c.order.Remove(el)
	c.totalBytes -= len(entry.body)
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
}

func (c *boundedETagCache) pruneExpiredLocked(now time.Time) {
	for el := c.order.Back(); el != nil; {
		prev := el.Prev()
		entry := el.Value.(*cachedResp)
		if !now.Before(entry.expiresAt) {
			c.removeElementLocked(el)
		}
		el = prev
	}
}

func (c *boundedETagCache) get(accountID, reqURL string) (cachedResp, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := etagCacheKey(accountID, reqURL)
	el, ok := c.entries[key]
	if !ok {
		return cachedResp{}, false
	}
	entry := el.Value.(*cachedResp)
	if entry.accountID != accountID || !c.now().Before(entry.expiresAt) {
		c.removeElementLocked(el)
		return cachedResp{}, false
	}
	c.order.MoveToFront(el)
	return cachedResp{
		key:       entry.key,
		accountID: entry.accountID,
		etag:      entry.etag,
		body:      append([]byte(nil), entry.body...),
		headers:   entry.headers.Clone(),
		expiresAt: entry.expiresAt,
	}, true
}

func (c *boundedETagCache) touch(accountID, reqURL string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := etagCacheKey(accountID, reqURL)
	el, ok := c.entries[key]
	if !ok {
		return
	}
	entry := el.Value.(*cachedResp)
	if entry.accountID != accountID {
		return
	}
	entry.expiresAt = c.now().Add(c.ttl)
	c.order.MoveToFront(el)
}

func (c *boundedETagCache) set(accountID, reqURL, etag string, body []byte, hdrs ...http.Header) {
	if etag == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.pruneExpiredLocked(now)
	key := etagCacheKey(accountID, reqURL)
	if el, ok := c.entries[key]; ok {
		c.removeElementLocked(el)
	}
	if len(body) > c.maxBytes || c.maxEntries <= 0 {
		return
	}
	var cachedHdrs http.Header
	if len(hdrs) > 0 {
		cachedHdrs = cloneCachedPaginationHeaders(hdrs[0])
	}
	entry := &cachedResp{
		key:       key,
		accountID: accountID,
		etag:      etag,
		body:      append([]byte(nil), body...),
		headers:   cachedHdrs,
		expiresAt: now.Add(c.ttl),
	}
	el := c.order.PushFront(entry)
	c.entries[key] = el
	c.totalBytes += len(entry.body)
	for c.order.Len() > c.maxEntries || c.totalBytes > c.maxBytes {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.removeElementLocked(oldest)
	}
}

func (c *boundedETagCache) evictAccount(accountID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for el := c.order.Front(); el != nil; {
		next := el.Next()
		entry := el.Value.(*cachedResp)
		if entry.accountID == accountID {
			c.removeElementLocked(el)
		}
		el = next
	}
}

// EvictAccount purges all cached HTTP ETag responses and GitLab auth/user entries belonging to accountID.
func EvictAccount(accountID string) {
	etagCache.evictAccount(accountID)
	glAuthCache.evictAccount(accountID)
}

type httpStatusError struct {
	StatusCode int
	Host       string
	Body       string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d from %s: %s", e.StatusCode, e.Host, e.Body)
}

func isHTTPStatus(err error, status int) bool {
	if err == nil {
		return false
	}
	var se *httpStatusError
	if errors.As(err, &se) {
		return se.StatusCode == status
	}
	return strings.HasPrefix(err.Error(), fmt.Sprintf("HTTP %d ", status))
}

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:8])
}

func doCachedGET(ctx context.Context, client *http.Client, accountID, reqURL string, headers map[string]string) ([]byte, error) {
	body, _, err := doCachedGETWithHeaders(ctx, client, accountID, reqURL, headers)
	return body, err
}

func doCachedGETWithHeaders(ctx context.Context, client *http.Client, accountID, reqURL string, headers map[string]string) ([]byte, http.Header, error) {
	cached, hasCache := etagCache.get(accountID, reqURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if hasCache && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		if hasCache && cached.accountID == accountID && etagCache.now().Before(cached.expiresAt) {
			return cached.body, cached.headers.Clone(), nil
		}
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotModified && hasCache && cached.accountID == accountID {
		etagCache.touch(accountID, reqURL)
		return cached.body, cached.headers.Clone(), nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, &httpStatusError{
			StatusCode: resp.StatusCode,
			Host:       req.Host,
			Body:       store.Redact(string(body)),
		}
	}
	clonedHdrs := cloneCachedPaginationHeaders(resp.Header)
	if etag := resp.Header.Get("ETag"); etag != "" {
		etagCache.set(accountID, reqURL, etag, body, clonedHdrs)
	}
	return body, clonedHdrs, nil
}
