package downloader

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var nodeVersionRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// ReleaseAsset describes a verified downloadable Windows archive or binary.
type ReleaseAsset struct {
	ServiceID string `json:"serviceId"`
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	PageURL   string `json:"pageUrl"`
}

// OfficialDownloadPages maps built-in and preset service IDs to official Windows download pages.
func OfficialDownloadPages() map[string]string {
	return map[string]string{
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
}

// ResolveLatestRelease queries official release endpoints and reads the matching SHA-256
// checksum so installs never rely on stale hardcoded hashes.
// Note: redis-windows does not publish a known checksums asset, so its SHA256 is returned empty and
// DownloadAndExtractZip will fail closed until the caller provides a verified SHA-256 hash.
func ResolveLatestRelease(serviceID string) (ReleaseAsset, error) {
	pages := OfficialDownloadPages()
	switch strings.ToLower(strings.TrimSpace(serviceID)) {
	case "mailpit":
		return resolveGitHubZip("mailpit", "axllent/mailpit", "mailpit-windows-amd64.zip", "checksums.txt", pages["mailpit"])
	case "redis":
		return resolveGitHubZip("redis", "redis-windows/redis-windows", "windows-x64", "", pages["redis"])
	case "caddy":
		return resolveGitHubVerifiedAsset("caddy", "caddyserver/caddy", ".zip", "windows_amd64", "", "checksums.txt", pages["caddy"])
	case "meilisearch":
		return resolveGitHubVerifiedAsset("meilisearch", "meilisearch/meilisearch", ".exe", "windows-amd64", "meilisearch-windows-amd64.exe", "checksums.txt", pages["meilisearch"])
	case "composer":
		return resolveComposer(pages["composer"])
	case "node":
		return resolveNode(pages["node"])
	default:
		return ReleaseAsset{
			ServiceID: serviceID,
			PageURL:   pages[strings.ToLower(serviceID)],
		}, fmt.Errorf("automatic release lookup not configured for %s; paste an HTTPS zip URL from %s", serviceID, pages[strings.ToLower(serviceID)])
	}
}

func validateGitHubAssetURL(rawURL string) error {
	_, err := validateHTTPSURL(rawURL, false, "github.com", "objects.githubusercontent.com")
	return err
}

func resolveGitHubZip(serviceID, repo, matchSubstr, checksumAsset, pageURL string) (ReleaseAsset, error) {
	client := newSafeHTTPClient(10*time.Second, "api.github.com", "github.com", "objects.githubusercontent.com")
	return fetchGitHubZip(client, "https://api.github.com/repos/"+repo+"/releases/latest", serviceID, repo, matchSubstr, checksumAsset, pageURL)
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
		return ReleaseAsset{}, fmt.Errorf("no Windows zip matching %q found in %s %s", matchSubstr, repo, rel.TagName)
	}
	if err := validateGitHubAssetURL(zipURL); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid release archive URL for %s: %w", repo, err)
	}

	sum := ""
	if checksumAsset != "" {
		if checksumURL == "" {
			return ReleaseAsset{}, fmt.Errorf("checksum asset %q not found in %s %s", checksumAsset, repo, rel.TagName)
		}
		if err := validateGitHubAssetURL(checksumURL); err != nil {
			return ReleaseAsset{}, fmt.Errorf("invalid checksum asset URL for %s: %w", repo, err)
		}
		cReq, err := http.NewRequest(http.MethodGet, checksumURL, nil)
		if err != nil {
			return ReleaseAsset{}, fmt.Errorf("build checksum request for %s: %w", repo, err)
		}
		cReq.Header.Set("User-Agent", "dev0-desktop")
		cResp, err := client.Do(cReq)
		if err != nil {
			return ReleaseAsset{}, fmt.Errorf("fetch checksums for %s: %w", repo, err)
		}
		var raw []byte
		var readErr error
		statusCode := cResp.StatusCode
		func() {
			defer func() { _ = cResp.Body.Close() }()
			if statusCode == http.StatusOK {
				raw, readErr = io.ReadAll(io.LimitReader(cResp.Body, (1<<20)+1))
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(cResp.Body, 4<<10))
		}()
		if statusCode != http.StatusOK {
			return ReleaseAsset{}, fmt.Errorf("checksum fetch HTTP %d for %s", statusCode, repo)
		}
		if readErr != nil {
			return ReleaseAsset{}, fmt.Errorf("read checksums for %s: %w", repo, readErr)
		}
		if len(raw) > 1<<20 {
			return ReleaseAsset{}, fmt.Errorf("checksum file for %s exceeds 1 MiB limit", repo)
		}
		sum = parseChecksumForFile(string(raw), zipName)
		if sum == "" {
			return ReleaseAsset{}, fmt.Errorf("SHA-256 checksum for %q not found in %s", zipName, checksumAsset)
		}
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
		} else if selected == nil && strings.HasSuffix(lower, lowerExt) && strings.Contains(lower, lowerMatch) {
			selected = a
		}
		if lowerChecksum != "" && checksumURL == "" {
			if lower == lowerChecksum || strings.HasSuffix(lower, "_"+lowerChecksum) {
				checksumURL = a.BrowserDownloadURL
			}
		}
	}
	if selected == nil || selected.BrowserDownloadURL == "" {
		return ReleaseAsset{}, fmt.Errorf("no Windows %s asset matching %q found in %s %s", ext, matchSubstr, repo, rel.TagName)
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
		return ReleaseAsset{}, fmt.Errorf("Composer versions HTTP %d", resp.StatusCode)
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
			return ReleaseAsset{}, fmt.Errorf("Composer SHA-256 checksum missing for %s", ver)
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

func resolveNode(pageURL string) (ReleaseAsset, error) {
	client := newSafeHTTPClient(10*time.Second, "nodejs.org")
	return fetchNode(client, "https://nodejs.org/dist/index.json", "https://nodejs.org", pageURL)
}

func fetchNode(client *http.Client, indexURL, baseURL, pageURL string) (ReleaseAsset, error) {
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
		return ReleaseAsset{}, fmt.Errorf("Node.js index HTTP %d", resp.StatusCode)
	}
	var releases []struct {
		Version string          `json:"version"`
		LTS     json.RawMessage `json:"lts"`
		Files   []string        `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&releases); err != nil {
		return ReleaseAsset{}, err
	}

	var chosenVersion string
	var fallbackVersion string
	for _, r := range releases {
		hasWinZip := false
		for _, f := range r.Files {
			if f == "win-x64-zip" {
				hasWinZip = true
				break
			}
		}
		if !hasWinZip {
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
		return ReleaseAsset{}, fmt.Errorf("no Windows x64 Node.js zip release found")
	}

	verTag := chosenVersion
	if !strings.HasPrefix(verTag, "v") {
		verTag = "v" + verTag
	}
	zipName := "node-" + verTag + "-win-x64.zip"
	base := strings.TrimRight(baseURL, "/")
	zipURL := base + "/dist/" + verTag + "/" + zipName
	sumsURL := base + "/dist/" + verTag + "/SHASUMS256.txt"
	if _, err := validateHTTPSURL(zipURL, false, "nodejs.org"); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid Node.js download URL: %w", err)
	}
	if _, err := validateHTTPSURL(sumsURL, false, "nodejs.org"); err != nil {
		return ReleaseAsset{}, fmt.Errorf("invalid Node.js checksum URL: %w", err)
	}

	rawSums, err := fetchTextCapped(client, sumsURL, 1<<20, "dev0-desktop")
	if err != nil {
		return ReleaseAsset{}, fmt.Errorf("fetch Node.js SHASUMS256.txt: %w", err)
	}
	sum := parseChecksumForFile(rawSums, zipName)
	if sum == "" {
		return ReleaseAsset{}, fmt.Errorf("SHA-256 checksum for %q not found in Node.js SHASUMS256.txt", zipName)
	}
	return ReleaseAsset{
		ServiceID: "node",
		Version:   strings.TrimPrefix(verTag, "v"),
		URL:       zipURL,
		SHA256:    sum,
		PageURL:   pageURL,
	}, nil
}
