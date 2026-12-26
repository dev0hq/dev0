package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
)

// dynamicUpdaterProvider lets SetUpdateChannel hot-swap stable <-> prerelease providers
// even after Wails v3's Updater.Init locks the provider slice (ErrAlreadyConfigured).
type dynamicUpdaterProvider struct {
	mu      sync.RWMutex
	name    string
	channel string
	inner   updater.Provider
	buildFn func(channel string) (updater.Provider, error)
}

func newDynamicUpdaterProvider(name, initialChannel string, buildFn func(channel string) (updater.Provider, error)) (*dynamicUpdaterProvider, error) {
	norm, err := normalizeUpdateChannel(initialChannel)
	if err != nil {
		return nil, err
	}
	inner, err := buildFn(norm)
	if err != nil {
		return nil, err
	}
	return &dynamicUpdaterProvider{
		name:    name,
		channel: norm,
		inner:   inner,
		buildFn: buildFn,
	}, nil
}

func (p *dynamicUpdaterProvider) Name() string { return p.name }

func (p *dynamicUpdaterProvider) Channel() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.channel
}

func (p *dynamicUpdaterProvider) SetChannel(channel string) error {
	norm, err := normalizeUpdateChannel(channel)
	if err != nil {
		return err
	}
	next, err := p.buildFn(norm)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.channel = norm
	p.inner = next
	p.mu.Unlock()
	return nil
}

func (p *dynamicUpdaterProvider) Check(ctx context.Context, req updater.CheckRequest) (*updater.Release, error) {
	p.mu.RLock()
	inner := p.inner
	ch := p.channel
	p.mu.RUnlock()
	rel, err := inner.Check(ctx, req)
	if err != nil || rel == nil {
		return rel, err
	}
	if rel.Metadata == nil {
		rel.Metadata = map[string]any{}
	}
	rel.Metadata[updaterMetadataChannelKey] = ch
	if rel.Channel == "" {
		rel.Channel = ch
	}
	return rel, nil
}

func (p *dynamicUpdaterProvider) Download(ctx context.Context, rel *updater.Release, dst io.Writer, onProgress func(int64, int64)) error {
	p.mu.RLock()
	inner := p.inner
	ch := p.channel
	p.mu.RUnlock()
	if rel != nil && rel.Metadata != nil {
		if checkedCh, ok := rel.Metadata[updaterMetadataChannelKey].(string); ok && checkedCh != "" && checkedCh != ch {
			return fmt.Errorf("update channel changed (%s -> %s); check for updates again", checkedCh, ch)
		}
	}
	return inner.Download(ctx, rel, dst, onProgress)
}

// prereleaseManifestProvider discovers the latest non-draft prerelease manifest.json asset
// on GitHub Releases and delegates parsing/download to Wails' endpoint provider so Ed25519ph
// verification stays strictly fail-closed on prerelease channels too.
type prereleaseManifestProvider struct {
	mu          sync.Mutex
	apiURL      string
	client      *http.Client
	endpointPrv updater.Provider
}

func newPrereleaseManifestProvider(apiURL string, client *http.Client) *prereleaseManifestProvider {
	if strings.TrimSpace(apiURL) == "" {
		apiURL = updaterReleasesAPIURL
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &prereleaseManifestProvider{
		apiURL: apiURL,
		client: client,
	}
}

func (p *prereleaseManifestProvider) Name() string { return "endpoint" }

func isAllowedUpdaterAssetURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "github.com" || host == "objects.githubusercontent.com"
}

func (p *prereleaseManifestProvider) Check(ctx context.Context, req updater.CheckRequest) (*updater.Release, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, p.apiURL, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	httpReq.Header.Set("User-Agent", "dev0-desktop")
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("fetch prerelease list: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prerelease list HTTP %d", resp.StatusCode)
	}
	var releases []struct {
		Draft      bool `json:"draft"`
		Prerelease bool `json:"prerelease"`
		Assets     []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&releases); err != nil {
		return nil, fmt.Errorf("decode prerelease list: %w", err)
	}
	var manifestURL string
	for _, r := range releases {
		if r.Draft || !r.Prerelease {
			continue
		}
		for _, asset := range r.Assets {
			if strings.EqualFold(asset.Name, "manifest.json") && strings.TrimSpace(asset.BrowserDownloadURL) != "" {
				manifestURL = strings.TrimSpace(asset.BrowserDownloadURL)
				break
			}
		}
		if manifestURL != "" {
			break
		}
	}
	if manifestURL == "" {
		return nil, nil
	}
	if !isAllowedUpdaterAssetURL(manifestURL) {
		return nil, fmt.Errorf("prerelease manifest URL host not allowed: %q", manifestURL)
	}
	ep, err := endpoint.New(endpoint.Config{
		URL:        manifestURL,
		Channel:    UpdateChannelPrerelease,
		HTTPClient: p.client,
	})
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.endpointPrv = ep
	p.mu.Unlock()
	return ep.Check(ctx, req)
}

func (p *prereleaseManifestProvider) Download(ctx context.Context, rel *updater.Release, dst io.Writer, onProgress func(int64, int64)) error {
	p.mu.Lock()
	ep := p.endpointPrv
	p.mu.Unlock()
	if ep == nil {
		return errors.New("prerelease manifest provider not checked yet")
	}
	return ep.Download(ctx, rel, dst, onProgress)
}
