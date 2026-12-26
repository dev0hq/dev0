package downloader

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var nodeVersionRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// ReleaseAsset describes a verified downloadable archive or binary.
type ReleaseAsset struct {
	ServiceID string `json:"serviceId"`
	Version   string `json:"version"`
	OS        string `json:"os,omitempty"`
	Arch      string `json:"arch,omitempty"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	PageURL   string `json:"pageUrl"`
}

// RuntimeFeedEntry describes a single platform/arch release inside a runtime manifest feed.
type RuntimeFeedEntry struct {
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Format  string `json:"format,omitempty"`
}

// RuntimeFeedManifest is the structured JSON feed schema for PHP, MySQL, Postgres, and Nginx releases.
type RuntimeFeedManifest struct {
	ServiceID string             `json:"serviceId"`
	UpdatedAt string             `json:"updatedAt,omitempty"`
	Releases  []RuntimeFeedEntry `json:"releases"`
}

var runtimeManifestFeeds = map[string]struct {
	feedURL      string
	allowedHosts []string
}{
	"php": {
		feedURL:      "https://raw.githubusercontent.com/dev0hq/runtime-feeds/main/php.json",
		allowedHosts: []string{"raw.githubusercontent.com", "windows.php.net", "www.php.net", "github.com", "objects.githubusercontent.com"},
	},
	"mysql": {
		feedURL:      "https://raw.githubusercontent.com/dev0hq/runtime-feeds/main/mysql.json",
		allowedHosts: []string{"raw.githubusercontent.com", "dev.mysql.com", "cdn.mysql.com", "github.com", "objects.githubusercontent.com"},
	},
	"postgres": {
		feedURL:      "https://raw.githubusercontent.com/dev0hq/runtime-feeds/main/postgres.json",
		allowedHosts: []string{"raw.githubusercontent.com", "get.enterprisedb.com", "sbp.enterprisedb.com", "ftp.postgresql.org", "github.com", "objects.githubusercontent.com"},
	},
	"nginx": {
		feedURL:      "https://raw.githubusercontent.com/dev0hq/runtime-feeds/main/nginx.json",
		allowedHosts: []string{"raw.githubusercontent.com", "nginx.org", "github.com", "objects.githubusercontent.com"},
	},
}

func normalizeReleasePlatform(goos, goarch string) (string, string, error) {
	osName := strings.ToLower(strings.TrimSpace(goos))
	if osName == "" {
		osName = runtime.GOOS
	}
	switch osName {
	case "windows", "darwin", "linux":
	default:
		return "", "", fmt.Errorf("unsupported OS %q (supported: windows, darwin, linux)", goos)
	}
	archName := strings.ToLower(strings.TrimSpace(goarch))
	if archName == "" {
		archName = runtime.GOARCH
	}
	switch archName {
	case "amd64", "x64", "x86_64":
		archName = "amd64"
	case "arm64", "aarch64":
		archName = "arm64"
	default:
		return "", "", fmt.Errorf("unsupported architecture %q (supported: amd64, arm64)", goarch)
	}
	return osName, archName, nil
}

// OfficialDownloadPages maps built-in and preset service IDs to official Windows download pages.
func OfficialDownloadPages() map[string]string {
	return OfficialDownloadPagesForOS("windows")
}

// OfficialDownloadPagesForOS maps built-in and preset service IDs to official download pages for goos.
func OfficialDownloadPagesForOS(goos string) map[string]string {
	pages := map[string]string{
		"mailpit":     "https://github.com/axllent/mailpit/releases/latest",
		"nginx":       "https://nginx.org/en/download.html",
		"php":         "https://windows.php.net/download/",
		"mysql":       "https://dev.mysql.com/downloads/mysql/",
		"postgres":    "https://www.enterprisedb.com/download-postgresql-binaries",
		"redis":       "https://github.com/redis-windows/redis-windows/releases/latest",
		"caddy":       "https://github.com/caddyserver/caddy/releases/latest",
		"meilisearch": "https://github.com/meilisearch/meilisearch/releases/latest",
		"composer":    "https://getcomposer.org/download/",
		"node":        "https://nodejs.org/en/download",
	}
	switch strings.ToLower(strings.TrimSpace(goos)) {
	case "darwin":
		pages["php"] = "https://www.php.net/downloads.php"
		pages["redis"] = "https://github.com/redis/redis/releases/latest"
		pages["postgres"] = "https://www.postgresql.org/download/macosx/"
	case "linux":
		pages["php"] = "https://www.php.net/downloads.php"
		pages["redis"] = "https://github.com/redis/redis/releases/latest"
		pages["postgres"] = "https://www.postgresql.org/download/linux/"
	}
	return pages
}

// ResolveLatestRelease queries official release endpoints for the current OS/arch and enforces SHA-256 verification.
func ResolveLatestRelease(serviceID string) (ReleaseAsset, error) {
	return ResolveLatestReleaseForPlatform(serviceID, runtime.GOOS, runtime.GOARCH)
}

// ResolveLatestReleaseForPlatform queries official release endpoints or manifest feeds for (goos, goarch)
// and requires a verified SHA-256 checksum on every returned asset (fail-closed; no unverified fallback).
func ResolveLatestReleaseForPlatform(serviceID, goos, goarch string) (ReleaseAsset, error) {
	id := strings.ToLower(strings.TrimSpace(serviceID))
	osName, archName, err := normalizeReleasePlatform(goos, goarch)
	if err != nil {
		return ReleaseAsset{ServiceID: id}, err
	}
	pages := OfficialDownloadPagesForOS(osName)
	var asset ReleaseAsset
	switch id {
	case "mailpit":
		ext, match := mailpitAssetPattern(osName, archName)
		asset, err = resolveGitHubVerifiedAsset("mailpit", "axllent/mailpit", ext, match, "", "checksums.txt", pages["mailpit"])
	case "redis":
		// Fail closed: never return an unverified Redis asset without a SHA-256 checksum or digest.
		ext, match := redisAssetPattern(osName, archName)
		if match == "" {
			return ReleaseAsset{ServiceID: id, OS: osName, Arch: archName, PageURL: pages[id]},
				fmt.Errorf("verified binary release lookup for redis on %s/%s is not available; install via system package manager or supply a SHA-256 verified archive", osName, archName)
		}
		asset, err = resolveGitHubVerifiedAsset("redis", "redis-windows/redis-windows", ext, match, "", "checksums.txt", pages["redis"])
	case "caddy":
		ext := ".tar.gz"
		if osName == "windows" {
			ext = ".zip"
		}
		match := fmt.Sprintf("%s_%s", osName, archName)
		asset, err = resolveGitHubVerifiedAsset("caddy", "caddyserver/caddy", ext, match, "", "checksums.txt", pages["caddy"])
	case "meilisearch":
		ext, match, exact := meilisearchAssetPattern(osName, archName)
		asset, err = resolveGitHubVerifiedAsset("meilisearch", "meilisearch/meilisearch", ext, match, exact, "checksums.txt", pages["meilisearch"])
	case "composer":
		asset, err = resolveComposer(pages["composer"])
	case "node":
		asset, err = resolveNodeForPlatform(osName, archName, pages["node"])
	case "php", "mysql", "postgres", "nginx":
		feed := runtimeManifestFeeds[id]
		client := newSafeHTTPClient(10*time.Second, feed.allowedHosts...)
		asset, err = fetchManifestFeed(client, feed.feedURL, id, osName, archName, pages[id], feed.allowedHosts...)
	default:
		return ReleaseAsset{
			ServiceID: serviceID,
			OS:        osName,
			Arch:      archName,
			PageURL:   pages[id],
		}, fmt.Errorf("automatic release lookup not configured for %s; paste an HTTPS archive URL from %s", serviceID, pages[id])
	}
	if err != nil {
		return ReleaseAsset{}, err
	}
	if _, perr := parseSHA256Hex(asset.SHA256); perr != nil {
		return ReleaseAsset{}, fmt.Errorf("verified SHA-256 checksum required for %s (%s/%s): %w", id, osName, archName, perr)
	}
	asset.OS = osName
	asset.Arch = archName
	return asset, nil
}

func mailpitAssetPattern(osName, archName string) (ext, match string) {
	if osName == "windows" {
		return ".zip", fmt.Sprintf("mailpit-windows-%s.zip", archName)
	}
	return ".tar.gz", fmt.Sprintf("mailpit-%s-%s.tar.gz", osName, archName)
}

func redisAssetPattern(osName, archName string) (ext, match string) {
	if osName != "windows" {
		return "", ""
	}
	if archName == "arm64" {
		return ".zip", "windows-arm64"
	}
	return ".zip", "windows-x64"
}

func meilisearchAssetPattern(osName, archName string) (ext, match, exact string) {
	if osName == "windows" {
		m := fmt.Sprintf("windows-%s", archName)
		return ".exe", m, "meilisearch-" + m + ".exe"
	}
	if osName == "darwin" {
		alt := "macos-amd64"
		if archName == "arm64" {
			alt = "macos-apple-silicon"
		}
		return "", alt, "meilisearch-" + alt
	}
	m := fmt.Sprintf("linux-%s", archName)
	if archName == "arm64" {
		m = "linux-aarch64"
	}
	return "", m, "meilisearch-" + m
}

func nodeTargetForPlatform(osName, archName string) (fileKey, fileName string, err error) {
	switch osName + "/" + archName {
	case "windows/amd64":
		return "win-x64-zip", "win-x64.zip", nil
	case "windows/arm64":
		return "win-arm64-zip", "win-arm64.zip", nil
	case "darwin/amd64":
		return "osx-x64-tar", "darwin-x64.tar.gz", nil
	case "darwin/arm64":
		return "osx-arm64-tar", "darwin-arm64.tar.gz", nil
	case "linux/amd64":
		return "linux-x64", "linux-x64.tar.xz", nil
	case "linux/arm64":
		return "linux-arm64", "linux-arm64.tar.xz", nil
	default:
		return "", "", fmt.Errorf("unsupported Node.js platform %s/%s", osName, archName)
	}
}

func fetchManifestFeed(client *http.Client, feedURL, serviceID, goos, goarch, pageURL string, allowedHosts ...string) (ReleaseAsset, error) {
	osName, archName, err := normalizeReleasePlatform(goos, goarch)
	if err != nil {
		return ReleaseAsset{}, err
	}
	if _, err := validateHTTPSURL(feedURL, false, allowedHosts...); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid manifest feed URL for %s: %w", serviceID, err)
	}
	raw, err := fetchTextCapped(client, feedURL, 1<<20, "dev0-desktop")
	if err != nil {
		return ReleaseAsset{}, fmt.Errorf("fetch %s manifest feed: %w", serviceID, err)
	}
	var manifest RuntimeFeedManifest
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		return ReleaseAsset{}, fmt.Errorf("decode %s manifest feed: %w", serviceID, err)
	}
	for _, rel := range manifest.Releases {
		if !strings.EqualFold(rel.OS, osName) || !strings.EqualFold(rel.Arch, archName) {
			continue
		}
		ver := strings.TrimPrefix(strings.TrimSpace(rel.Version), "v")
		if ver == "" || strings.Contains(ver, "..") || strings.ContainsAny(ver, `/\`) {
			return ReleaseAsset{}, fmt.Errorf("invalid %s release version %q in manifest feed", serviceID, rel.Version)
		}
		if _, err := validateHTTPSURL(rel.URL, false, allowedHosts...); err != nil {
			return ReleaseAsset{}, fmt.Errorf("invalid %s asset URL in manifest feed: %w", serviceID, err)
		}
		sum, err := parseSHA256Hex(rel.SHA256)
		if err != nil {
			return ReleaseAsset{}, fmt.Errorf("missing or invalid SHA-256 checksum for %s %s (%s/%s): %w", serviceID, ver, osName, archName, err)
		}
		return ReleaseAsset{
			ServiceID: serviceID,
			Version:   ver,
			OS:        osName,
			Arch:      archName,
			URL:       strings.TrimSpace(rel.URL),
			SHA256:    sum,
			PageURL:   pageURL,
		}, nil
	}
	return ReleaseAsset{}, fmt.Errorf("no verified %s release found for %s/%s in manifest feed", serviceID, osName, archName)
}

func validateGitHubAssetURL(rawURL string) error {
	_, err := validateHTTPSURL(rawURL, false, "github.com", "objects.githubusercontent.com")
	return err
}

func fetchGitHubZip(client *http.Client, apiURL, serviceID, repo, matchSubstr, checksumAsset, pageURL string) (ReleaseAsset, error) {
	req, err := http.NewRequest(http.MethodGet, apiURL, nil)
	if err != nil {
		return ReleaseAsset{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "dev0-desktop")
	resp, err := client.Do(req)
	if err != nil {
		return ReleaseAsset{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ReleaseAsset{}, fmt.Errorf("GitHub API HTTP %d for %s", resp.StatusCode, repo)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return ReleaseAsset{}, err
	}
	var zipName, zipURL, checksumURL string
	for _, a := range rel.Assets {
		lower := strings.ToLower(a.Name)
		if strings.HasSuffix(lower, ".zip") && strings.Contains(lower, strings.ToLower(matchSubstr)) && zipURL == "" {
			zipName = a.Name
			zipURL = a.BrowserDownloadURL
		}
		if checksumAsset != "" && strings.EqualFold(a.Name, checksumAsset) {
			checksumURL = a.BrowserDownloadURL
		}
	}
	if zipURL == "" {
		return ReleaseAsset{}, fmt.Errorf("no zip matching %q found in %s %s", matchSubstr, repo, rel.TagName)
	}
	if err := validateGitHubAssetURL(zipURL); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid release archive URL for %s: %w", repo, err)
	}

	if checksumAsset == "" || checksumURL == "" {
		return ReleaseAsset{}, fmt.Errorf("SHA-256 checksum asset %q required but not found in %s %s", checksumAsset, repo, rel.TagName)
	}
	if err := validateGitHubAssetURL(checksumURL); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid checksum asset URL for %s: %w", repo, err)
	}
	raw, err := fetchTextCapped(client, checksumURL, 1<<20, "dev0-desktop")
	if err != nil {
		return ReleaseAsset{}, fmt.Errorf("fetch checksums for %s: %w", repo, err)
	}
	sum := parseChecksumForFile(raw, zipName)
	if sum == "" {
		return ReleaseAsset{}, fmt.Errorf("SHA-256 checksum for %q not found in %s", zipName, checksumAsset)
	}
	return ReleaseAsset{
		ServiceID: serviceID,
		Version:   strings.TrimPrefix(rel.TagName, "v"),
		URL:       zipURL,
		SHA256:    sum,
		PageURL:   pageURL,
	}, nil
}

func parseChecksumForFile(content, fileName string) string {
	target := strings.ToLower(strings.TrimSpace(fileName))
	if target == "" {
		return ""
	}
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		cand := strings.TrimPrefix(fields[1], "*")
		cand = strings.TrimPrefix(cand, "./")
		cand = strings.TrimPrefix(cand, `.`+`\`)
		if !strings.EqualFold(cand, target) {
			continue
		}
		sum, err := parseSHA256Hex(fields[0])
		if err != nil {
			continue
		}
		return sum
	}
	return ""
}

type githubReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
}

func resolveGitHubVerifiedAsset(serviceID, repo, ext, matchSubstr, preferExact, checksumSuffix, pageURL string) (ReleaseAsset, error) {
	client := newSafeHTTPClient(10*time.Second, "api.github.com", "github.com", "objects.githubusercontent.com")
	return fetchGitHubVerifiedAsset(client, "https://api.github.com/repos/"+repo+"/releases/latest", serviceID, repo, ext, matchSubstr, preferExact, checksumSuffix, pageURL)
}

func fetchGitHubVerifiedAsset(client *http.Client, apiURL, serviceID, repo, ext, matchSubstr, preferExact, checksumSuffix, pageURL string) (ReleaseAsset, error) {
	req, err := http.NewRequest(http.MethodGet, apiURL, nil)
	if err != nil {
		return ReleaseAsset{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "dev0-desktop")
	resp, err := client.Do(req)
	if err != nil {
		return ReleaseAsset{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ReleaseAsset{}, fmt.Errorf("GitHub API HTTP %d for %s", resp.StatusCode, repo)
	}
	var rel struct {
		TagName string               `json:"tag_name"`
		Assets  []githubReleaseAsset `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return ReleaseAsset{}, err
	}

	var selected *githubReleaseAsset
	var checksumURL string
	lowerExt := strings.ToLower(ext)
	lowerMatch := strings.ToLower(matchSubstr)
	lowerExact := strings.ToLower(preferExact)
	lowerChecksum := strings.ToLower(checksumSuffix)
	for i := range rel.Assets {
		a := &rel.Assets[i]
		lower := strings.ToLower(a.Name)
		if lowerExact != "" && lower == lowerExact {
			selected = a
		} else if selected == nil && (lowerExt == "" || strings.HasSuffix(lower, lowerExt)) && strings.Contains(lower, lowerMatch) {
			selected = a
		}
		if lowerChecksum != "" && checksumURL == "" {
			if lower == lowerChecksum || strings.HasSuffix(lower, "_"+lowerChecksum) {
				checksumURL = a.BrowserDownloadURL
			}
		}
	}
	if selected == nil || selected.BrowserDownloadURL == "" {
		return ReleaseAsset{}, fmt.Errorf("no %s asset matching %q found in %s %s", ext, matchSubstr, repo, rel.TagName)
	}
	if err := validateGitHubAssetURL(selected.BrowserDownloadURL); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid release asset URL for %s: %w", repo, err)
	}

	sum := ""
	if checksumURL != "" {
		if err := validateGitHubAssetURL(checksumURL); err != nil {
			return ReleaseAsset{}, fmt.Errorf("invalid checksum asset URL for %s: %w", repo, err)
		}
		raw, err := fetchTextCapped(client, checksumURL, 1<<20, "dev0-desktop")
		if err != nil {
			return ReleaseAsset{}, fmt.Errorf("fetch checksums for %s: %w", repo, err)
		}
		sum = parseChecksumForFile(raw, selected.Name)
	}
	if sum == "" {
		sum = parseGitHubAssetDigest(selected.Digest)
	}
	if sum == "" {
		return ReleaseAsset{}, fmt.Errorf("SHA-256 checksum for %q not found in %s %s", selected.Name, repo, rel.TagName)
	}
	return ReleaseAsset{
		ServiceID: serviceID,
		Version:   strings.TrimPrefix(rel.TagName, "v"),
		URL:       selected.BrowserDownloadURL,
		SHA256:    sum,
		PageURL:   pageURL,
	}, nil
}

func parseGitHubAssetDigest(digest string) string {
	raw := strings.TrimSpace(digest)
	if len(raw) < 8 || !strings.EqualFold(raw[:7], "sha256:") {
		return ""
	}
	sum, err := parseSHA256Hex(raw[7:])
	if err != nil {
		return ""
	}
	return sum
}

func fetchTextCapped(client *http.Client, rawURL string, maxBytes int64, userAgent string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	var raw []byte
	var readErr error
	statusCode := resp.StatusCode
	func() {
		defer func() { _ = resp.Body.Close() }()
		if statusCode == http.StatusOK {
			raw, readErr = io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	}()
	if statusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", statusCode)
	}
	if readErr != nil {
		return "", readErr
	}
	if int64(len(raw)) > maxBytes {
		return "", fmt.Errorf("response exceeds %d byte limit", maxBytes)
	}
	return string(raw), nil
}

func resolveComposer(pageURL string) (ReleaseAsset, error) {
	client := newSafeHTTPClient(10*time.Second, "getcomposer.org")
	return fetchComposer(client, "https://getcomposer.org/versions", "https://getcomposer.org", pageURL)
}

func fetchComposer(client *http.Client, versionsURL, baseURL, pageURL string) (ReleaseAsset, error) {
	req, err := http.NewRequest(http.MethodGet, versionsURL, nil)
	if err != nil {
		return ReleaseAsset{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "dev0-desktop")
	resp, err := client.Do(req)
	if err != nil {
		return ReleaseAsset{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ReleaseAsset{}, fmt.Errorf("composer versions HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Stable []struct {
			Version string `json:"version"`
			Path    string `json:"path"`
			SHA256  string `json:"sha256"`
		} `json:"stable"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return ReleaseAsset{}, err
	}
	if len(payload.Stable) == 0 {
		return ReleaseAsset{}, fmt.Errorf("no stable Composer release found")
	}
	latest := payload.Stable[0]
	ver := strings.TrimSpace(latest.Version)
	relPath := strings.TrimSpace(latest.Path)
	if ver == "" || relPath == "" {
		return ReleaseAsset{}, fmt.Errorf("incomplete Composer release metadata")
	}
	if !strings.HasPrefix(relPath, "/download/") || strings.Contains(relPath, "..") || strings.Contains(relPath, `\`) {
		return ReleaseAsset{}, fmt.Errorf("invalid Composer download path %q", relPath)
	}
	archiveURL := strings.TrimRight(baseURL, "/") + relPath
	if _, err := validateHTTPSURL(archiveURL, false, "getcomposer.org"); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid Composer download URL: %w", err)
	}

	var sum string
	if strings.TrimSpace(latest.SHA256) != "" {
		parsed, perr := parseSHA256Hex(latest.SHA256)
		if perr != nil {
			return ReleaseAsset{}, fmt.Errorf("invalid Composer SHA-256 checksum: %w", perr)
		}
		sum = parsed
	} else {
		rawSum, serr := fetchTextCapped(client, archiveURL+".sha256sum", 4<<10, "dev0-desktop")
		if serr != nil {
			return ReleaseAsset{}, fmt.Errorf("fetch Composer checksum: %w", serr)
		}
		fields := strings.Fields(rawSum)
		if len(fields) == 0 {
			return ReleaseAsset{}, fmt.Errorf("composer SHA-256 checksum missing for %s", ver)
		}
		parsed, perr := parseSHA256Hex(fields[0])
		if perr != nil {
			return ReleaseAsset{}, fmt.Errorf("invalid Composer SHA-256 checksum for %s: %w", ver, perr)
		}
		sum = parsed
	}

	return ReleaseAsset{
		ServiceID: "composer",
		Version:   strings.TrimPrefix(ver, "v"),
		URL:       archiveURL,
		SHA256:    sum,
		PageURL:   pageURL,
	}, nil
}

func resolveNodeForPlatform(osName, archName, pageURL string) (ReleaseAsset, error) {
	client := newSafeHTTPClient(10*time.Second, "nodejs.org")
	return fetchNodeForPlatform(client, "https://nodejs.org/dist/index.json", "https://nodejs.org", osName, archName, pageURL)
}

func fetchNode(client *http.Client, indexURL, baseURL, pageURL string) (ReleaseAsset, error) {
	return fetchNodeForPlatform(client, indexURL, baseURL, "windows", "amd64", pageURL)
}

func fetchNodeForPlatform(client *http.Client, indexURL, baseURL, goos, goarch, pageURL string) (ReleaseAsset, error) {
	osName, archName, err := normalizeReleasePlatform(goos, goarch)
	if err != nil {
		return ReleaseAsset{}, err
	}
	fileKey, suffix, err := nodeTargetForPlatform(osName, archName)
	if err != nil {
		return ReleaseAsset{}, err
	}
	req, err := http.NewRequest(http.MethodGet, indexURL, nil)
	if err != nil {
		return ReleaseAsset{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "dev0-desktop")
	resp, err := client.Do(req)
	if err != nil {
		return ReleaseAsset{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ReleaseAsset{}, fmt.Errorf("node.js index HTTP %d", resp.StatusCode)
	}
	var releases []struct {
		Version string          `json:"version"`
		LTS     json.RawMessage `json:"lts"`
		Files   []string        `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&releases); err != nil {
		return ReleaseAsset{}, err
	}

	var chosenVersion, fallbackVersion string
	for _, r := range releases {
		hasFile := false
		for _, f := range r.Files {
			if f == fileKey {
				hasFile = true
				break
			}
		}
		if !hasFile {
			continue
		}
		ver := strings.TrimSpace(r.Version)
		if !nodeVersionRe.MatchString(ver) {
			continue
		}
		if fallbackVersion == "" {
			fallbackVersion = ver
		}
		var ltsName string
		if len(r.LTS) > 0 && json.Unmarshal(r.LTS, &ltsName) == nil && strings.TrimSpace(ltsName) != "" {
			chosenVersion = ver
			break
		}
	}
	if chosenVersion == "" {
		chosenVersion = fallbackVersion
	}
	if chosenVersion == "" {
		return ReleaseAsset{}, fmt.Errorf("no Node.js release found for %s/%s (%s)", osName, archName, fileKey)
	}

	verTag := chosenVersion
	if !strings.HasPrefix(verTag, "v") {
		verTag = "v" + verTag
	}
	archiveName := "node-" + verTag + "-" + suffix
	base := strings.TrimRight(baseURL, "/")
	archiveURL := base + "/dist/" + verTag + "/" + archiveName
	sumsURL := base + "/dist/" + verTag + "/SHASUMS256.txt"
	if _, err := validateHTTPSURL(archiveURL, false, "nodejs.org"); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid Node.js download URL: %w", err)
	}
	if _, err := validateHTTPSURL(sumsURL, false, "nodejs.org"); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid Node.js checksum URL: %w", err)
	}

	rawSums, err := fetchTextCapped(client, sumsURL, 1<<20, "dev0-desktop")
	if err != nil {
		return ReleaseAsset{}, fmt.Errorf("fetch Node.js SHASUMS256.txt: %w", err)
	}
	sum := parseChecksumForFile(rawSums, archiveName)
	if sum == "" {
		return ReleaseAsset{}, fmt.Errorf("SHA-256 checksum for %q not found in Node.js SHASUMS256.txt", archiveName)
	}
	return ReleaseAsset{
		ServiceID: "node",
		Version:   strings.TrimPrefix(verTag, "v"),
		OS:        osName,
		Arch:      archName,
		URL:       archiveURL,
		SHA256:    sum,
		PageURL:   pageURL,
	}, nil
}
