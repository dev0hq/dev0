package downloader

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var nodeVersionRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

func validateGitHubAssetURL(rawURL string) error {
	_, err := validateHTTPSURL(rawURL, false, "github.com", "objects.githubusercontent.com")
	return err
}

func fetchGitHubZip(client *http.Client, apiURL, serviceID, repo, matchSubstr, checksumAsset, pageURL string) (ReleaseAsset, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, apiURL, nil)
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
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, apiURL, nil)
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
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, rawURL, nil)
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
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, versionsURL, nil)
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
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, indexURL, nil)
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
