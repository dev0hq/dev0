package downloader

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"
)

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
	pubKey, err := ParseEd25519PublicKey(RuntimeFeedPublicKeyBase64)
	if err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid embedded runtime feed public key: %w", err)
	}
	requireSig := strings.TrimSpace(RuntimeFeedPublicKeyBase64) != ""
	return fetchManifestFeedSigned(client, feedURL, feedURL+".sig", pubKey, requireSig, serviceID, goos, goarch, pageURL, allowedHosts...)
}
