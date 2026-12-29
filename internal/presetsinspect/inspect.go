package presetsinspect

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/netguard"
)

const (
	maxPreviewBytes = 64 << 10 // 64 KiB
	maxObjectsCap   = 200
	maxSearchHits   = 50
)

var loopbackClient = &http.Client{
	Timeout: 8 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// S3Bucket summarizes one MinIO/S3 bucket.
type S3Bucket struct {
	Name         string `json:"name"`
	CreationDate string `json:"creationDate"`
}

// S3Object summarizes one object inside a MinIO/S3 bucket.
type S3Object struct {
	Key          string `json:"key"`
	Size         int64  `json:"size"`
	LastModified string `json:"lastModified"`
}

// MeiliIndex summarizes one Meilisearch index.
type MeiliIndex struct {
	UID        string `json:"uid"`
	PrimaryKey string `json:"primaryKey,omitempty"`
}

// MeiliSearchResult holds bounded search hits from a local Meilisearch index.
type MeiliSearchResult struct {
	Hits               []map[string]any `json:"hits"`
	EstimatedTotalHits int              `json:"estimatedTotalHits"`
	ProcessingTimeMs   int              `json:"processingTimeMs"`
}

func validateLoopbackEndpoint(raw string) (*url.URL, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return nil, fmt.Errorf("endpoint URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported scheme %q (use http or https)", u.Scheme)
	}
	if !netguard.IsLoopbackHost(u.Hostname()) {
		return nil, fmt.Errorf("inspector only connects to loopback hosts (got %q)", u.Hostname())
	}
	return u, nil
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// signS3V4 applies a minimal AWS Signature Version 4 header set for local MinIO S3 API calls.
func signS3V4(req *http.Request, payload []byte, accessKey, secretKey, region string, now time.Time) {
	if region == "" {
		region = "us-east-1"
	}
	amzDate := now.UTC().Format("20060102T150405Z")
	dateStamp := now.UTC().Format("20060102")
	payloadHash := sha256Hex(payload)

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if accessKey == "" || secretKey == "" {
		return
	}

	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	q := req.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var cq []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			cq = append(cq, url.QueryEscape(k)+"="+url.QueryEscape(v))
		}
	}
	canonicalQuery := strings.Join(cq, "&")
	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", req.URL.Host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+secretKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	sig := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))

	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, scope, signedHeaders, sig))
}

// ListMinIOBuckets lists buckets from a loopback MinIO/S3 endpoint.
func ListMinIOBuckets(endpoint, accessKey, secretKey string) ([]S3Bucket, error) {
	u, err := validateLoopbackEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	u.Path = "/"
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	signS3V4(req, nil, accessKey, secretKey, "us-east-1", time.Now())
	resp, err := loopbackClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("MinIO ListBuckets HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Buckets []S3Bucket `xml:"Buckets>Bucket"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&parsed); err != nil {
		return nil, err
	}
	if parsed.Buckets == nil {
		return []S3Bucket{}, nil
	}
	return parsed.Buckets, nil
}

// ListMinIOObjects lists up to 200 objects inside bucket matching prefix.
func ListMinIOObjects(endpoint, bucket, prefix, accessKey, secretKey string) ([]S3Object, error) {
	u, err := validateLoopbackEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	b := strings.Trim(strings.TrimSpace(bucket), "/")
	if b == "" || strings.Contains(b, "..") || strings.ContainsAny(b, `/\`) {
		return nil, fmt.Errorf("invalid bucket name %q", bucket)
	}
	u.Path = "/" + b
	q := u.Query()
	q.Set("list-type", "2")
	q.Set("max-keys", fmt.Sprintf("%d", maxObjectsCap))
	if p := strings.TrimSpace(prefix); p != "" {
		q.Set("prefix", p)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	signS3V4(req, nil, accessKey, secretKey, "us-east-1", time.Now())
	resp, err := loopbackClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("MinIO ListObjects HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Contents []struct {
			Key          string `xml:"Key"`
			Size         int64  `xml:"Size"`
			LastModified string `xml:"LastModified"`
		} `xml:"Contents"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&parsed); err != nil {
		return nil, err
	}
	out := make([]S3Object, 0, len(parsed.Contents))
	for _, c := range parsed.Contents {
		out = append(out, S3Object{Key: c.Key, Size: c.Size, LastModified: c.LastModified})
	}
	return out, nil
}

// ListMeilisearchIndexes lists indexes from a loopback Meilisearch endpoint.
func ListMeilisearchIndexes(endpoint, apiKey string) ([]MeiliIndex, error) {
	u, err := validateLoopbackEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	u.Path = "/indexes"
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if k := strings.TrimSpace(apiKey); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	resp, err := loopbackClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("meilisearch /indexes HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Results []MeiliIndex `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	if payload.Results == nil {
		return []MeiliIndex{}, nil
	}
	return payload.Results, nil
}

// SearchMeilisearchIndex runs a bounded search (max 50 hits) against a loopback Meilisearch index.
func SearchMeilisearchIndex(endpoint, indexUID, query, apiKey string) (MeiliSearchResult, error) {
	u, err := validateLoopbackEndpoint(endpoint)
	if err != nil {
		return MeiliSearchResult{}, err
	}
	uid := strings.TrimSpace(indexUID)
	if uid == "" || strings.ContainsAny(uid, `/\?#`) || strings.Contains(uid, "..") {
		return MeiliSearchResult{}, fmt.Errorf("invalid index UID %q", indexUID)
	}
	u.Path = "/indexes/" + url.PathEscape(uid) + "/search"
	body, _ := json.Marshal(map[string]any{"q": query, "limit": maxSearchHits})
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return MeiliSearchResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if k := strings.TrimSpace(apiKey); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	resp, err := loopbackClient.Do(req)
	if err != nil {
		return MeiliSearchResult{}, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 300 {
		return MeiliSearchResult{}, fmt.Errorf("meilisearch search HTTP %d", resp.StatusCode)
	}
	var out MeiliSearchResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxPreviewBytes*16)).Decode(&out); err != nil {
		return MeiliSearchResult{}, err
	}
	if out.Hits == nil {
		out.Hits = []map[string]any{}
	}
	return out, nil
}
