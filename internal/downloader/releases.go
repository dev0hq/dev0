package downloader

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ReleaseAsset describes a verified downloadable Windows archive.
type ReleaseAsset struct {
	ServiceID string `json:"serviceId"`
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	PageURL   string `json:"pageUrl"`
}

// OfficialDownloadPages maps built-in service IDs to official Windows archive pages.
func OfficialDownloadPages() map[string]string {
	return map[string]string{
		"mailpit":  "https://github.com/axllent/mailpit/releases/latest",
		"nginx":    "https://nginx.org/en/download.html",
		"php":      "https://windows.php.net/download/",
		"mysql":    "https://dev.mysql.com/downloads/mysql/",
		"postgres": "https://www.enterprisedb.com/download-postgresql-binaries",
		"redis":    "https://github.com/redis-windows/redis-windows/releases/latest",
	}
}

// ResolveLatestRelease queries GitHub Releases API (currently mailpit & redis-windows)
// and reads the matching SHA-256 from checksums.txt so installs never rely on stale hardcoded hashes.
// Note: redis-windows does not publish a known checksums asset, so its SHA256 is returned empty and
// DownloadAndExtractZip will fail closed until the caller provides a verified SHA-256 hash.
func ResolveLatestRelease(serviceID string) (ReleaseAsset, error) {
	pages := OfficialDownloadPages()
	switch strings.ToLower(strings.TrimSpace(serviceID)) {
	case "mailpit":
		return resolveGitHubZip("mailpit", "axllent/mailpit", "mailpit-windows-amd64.zip", "checksums.txt", pages["mailpit"])
	case "redis":
		return resolveGitHubZip("redis", "redis-windows/redis-windows", "windows-x64", "", pages["redis"])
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
