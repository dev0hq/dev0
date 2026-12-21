package proxy

import (
	"container/list"
	"crypto/tls"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

const defaultMaxTLSCache = 256

type certCacheEntry struct {
	domain      string
	certFile    string
	keyFile     string
	certModTime time.Time
	certSize    int64
	keyModTime  time.Time
	keySize     int64
	cert        *tls.Certificate
	elem        *list.Element
}

// SNIStore dynamically serves TLS certificates for routed domains using a bounded LRU cache.
// Certificates are reloaded atomically when their file paths, modtimes, or sizes change.
type SNIStore struct {
	routes     *RouteTable
	maxEntries int

	mu      sync.Mutex
	entries map[string]*certCacheEntry
	lru     *list.List
}

// NewSNIStore creates a bounded SNI certificate store backed by routes.
// If maxEntries <= 0, defaultMaxTLSCache (256) is used.
func NewSNIStore(routes *RouteTable, maxEntries int) *SNIStore {
	if maxEntries <= 0 {
		maxEntries = defaultMaxTLSCache
	}
	return &SNIStore{
		routes:     routes,
		maxEntries: maxEntries,
		entries:    make(map[string]*certCacheEntry),
		lru:        list.New(),
	}
}

// TLSConfig builds a hardened tls.Config enforcing TLS 1.2+, HTTP/2 ALPN, and dynamic SNI lookup.
func (s *SNIStore) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
		GetCertificate: s.GetCertificate,
	}
}

// GetCertificate resolves the TLS certificate matching hello.ServerName from the active RouteTable.
func (s *SNIStore) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if hello == nil || hello.ServerName == "" {
		return nil, errors.New("missing TLS server name")
	}
	domain, err := NormalizeHost(hello.ServerName)
	if err != nil {
		return nil, fmt.Errorf("invalid TLS server name: %w", err)
	}
	if s.routes == nil {
		return nil, fmt.Errorf("no route table configured for %s", domain)
	}
	route, ok := s.routes.lookupNormalized(domain)
	if !ok || !route.TLSEnabled {
		return nil, fmt.Errorf("no TLS certificate configured for %s", domain)
	}
	if route.CertFile == "" || route.KeyFile == "" {
		return nil, fmt.Errorf("incomplete TLS certificate paths for %s", domain)
	}

	certInfo, err := os.Stat(route.CertFile)
	if err != nil {
		return nil, fmt.Errorf("stat TLS cert for %s: %w", domain, err)
	}
	keyInfo, err := os.Stat(route.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("stat TLS key for %s: %w", domain, err)
	}

	s.mu.Lock()
	if ent, found := s.entries[domain]; found {
		if ent.certFile == route.CertFile &&
			ent.keyFile == route.KeyFile &&
			ent.certModTime.Equal(certInfo.ModTime()) &&
			ent.certSize == certInfo.Size() &&
			ent.keyModTime.Equal(keyInfo.ModTime()) &&
			ent.keySize == keyInfo.Size() {
			s.lru.MoveToFront(ent.elem)
			cert := ent.cert
			s.mu.Unlock()
			return cert, nil
		}
	}
	s.mu.Unlock()

	pair, err := tls.LoadX509KeyPair(route.CertFile, route.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load TLS keypair for %s: %w", domain, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if ent, found := s.entries[domain]; found {
		ent.certFile = route.CertFile
		ent.keyFile = route.KeyFile
		ent.certModTime = certInfo.ModTime()
		ent.certSize = certInfo.Size()
		ent.keyModTime = keyInfo.ModTime()
		ent.keySize = keyInfo.Size()
		ent.cert = &pair
		s.lru.MoveToFront(ent.elem)
		return ent.cert, nil
	}

	for len(s.entries) >= s.maxEntries {
		back := s.lru.Back()
		if back == nil {
			break
		}
		evicted, _ := back.Value.(*certCacheEntry)
		s.lru.Remove(back)
		if evicted != nil {
			delete(s.entries, evicted.domain)
		}
	}

	ent := &certCacheEntry{
		domain:      domain,
		certFile:    route.CertFile,
		keyFile:     route.KeyFile,
		certModTime: certInfo.ModTime(),
		certSize:    certInfo.Size(),
		keyModTime:  keyInfo.ModTime(),
		keySize:     keyInfo.Size(),
		cert:        &pair,
	}
	ent.elem = s.lru.PushFront(ent)
	s.entries[domain] = ent
	return ent.cert, nil
}

// Invalidate removes a cached certificate entry for domain so the next handshake reloads it.
func (s *SNIStore) Invalidate(domain string) {
	norm, err := NormalizeHost(domain)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ent, ok := s.entries[norm]; ok {
		s.lru.Remove(ent.elem)
		delete(s.entries, norm)
	}
}

// CachedCount returns the number of certificates currently held in the LRU cache.
func (s *SNIStore) CachedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}
