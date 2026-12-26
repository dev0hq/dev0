package httpclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxCollectionRunSteps  = 100
	MaxMultipartFileBytes  = 4 << 20 // 4 MiB per uploaded file
	MaxMultipartTotalBytes = 8 << 20 // 8 MiB combined file payload cap
)

// MultipartFile represents a single file attachment for multipart/form-data requests.
type MultipartFile struct {
	Field         string `json:"field"`
	Filename      string `json:"filename"`
	ContentType   string `json:"contentType,omitempty"`
	ContentBase64 string `json:"contentBase64"`
}

func sanitizeMultipartToken(s string) string {
	return strings.NewReplacer("\r", "", "\n", "", `"`, "").Replace(strings.TrimSpace(s))
}

// BuildMultipartBody encodes form fields and base64 file attachments into a multipart/form-data payload.
func BuildMultipartBody(fields map[string]string, files []MultipartFile) (io.Reader, string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	if len(fields) > 0 {
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := mw.WriteField(k, fields[k]); err != nil {
				return nil, "", err
			}
		}
	}

	totalBytes := 0
	for i, f := range files {
		field := sanitizeMultipartToken(f.Field)
		if field == "" {
			return nil, "", fmt.Errorf("file[%d]: field name is required", i)
		}
		filename := sanitizeMultipartToken(filepath.Base(strings.TrimSpace(f.Filename)))
		if filename == "" || filename == "." || filename == ".." {
			filename = fmt.Sprintf("upload-%d.bin", i+1)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(f.ContentBase64))
		if err != nil {
			return nil, "", fmt.Errorf("file[%d] (%s): invalid base64 content: %w", i, filename, err)
		}
		if len(raw) > MaxMultipartFileBytes {
			return nil, "", fmt.Errorf("file[%d] (%s): exceeds %d MiB limit", i, filename, MaxMultipartFileBytes>>20)
		}
		totalBytes += len(raw)
		if totalBytes > MaxMultipartTotalBytes {
			return nil, "", fmt.Errorf("multipart attachments exceed %d MiB combined limit", MaxMultipartTotalBytes>>20)
		}
		ct := sanitizeMultipartToken(f.ContentType)
		if ct == "" {
			ct = "application/octet-stream"
		}
		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, filename))
		hdr.Set("Content-Type", ct)
		part, err := mw.CreatePart(hdr)
		if err != nil {
			return nil, "", err
		}
		if _, err := part.Write(raw); err != nil {
			return nil, "", err
		}
	}

	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return &buf, mw.FormDataContentType(), nil
}

// SendMultipartWithContext executes an HTTP request carrying multipart form fields and file uploads.
func SendMultipartWithContext(parentCtx context.Context, req Request, files []MultipartFile) (Response, error) {
	resp, _, err := SendWithSetCookies(parentCtx, req, files)
	return resp, err
}

// SendWithSetCookies executes req (with optional multipart file uploads) and returns raw
// Set-Cookie header lines alongside the flattened Response so callers can preserve Expires
// commas accurately when updating a persistent Cookie Jar.
func SendWithSetCookies(parentCtx context.Context, req Request, files []MultipartFile) (Response, []string, error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		if len(files) > 0 {
			method = http.MethodPost
		} else {
			method = http.MethodGet
		}
	}
	target := strings.TrimSpace(req.URL)
	parsedURL, err := url.Parse(target)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return Response{}, nil, fmt.Errorf("URL must be a valid http:// or https:// URL")
	}

	var bodyReader io.Reader
	contentTypeOverride := ""
	if len(files) > 0 || len(req.Multipart) > 0 {
		br, ct, berr := BuildMultipartBody(req.Multipart, files)
		if berr != nil {
			return Response{}, nil, berr
		}
		bodyReader = br
		contentTypeOverride = ct
	} else {
		bodyReader = strings.NewReader(req.Body)
	}

	timeout := defaultRequestTimeout
	if req.TimeoutSec > 0 {
		if req.TimeoutSec > maxRequestTimeoutSecond {
			timeout = maxRequestTimeoutSecond * time.Second
		} else {
			timeout = time.Duration(req.TimeoutSec) * time.Second
		}
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return Response{}, nil, err
	}
	for k, v := range req.Headers {
		if strings.TrimSpace(k) != "" {
			httpReq.Header.Set(k, v)
		}
	}
	if contentTypeOverride != "" {
		httpReq.Header.Set("Content-Type", contentTypeOverride)
	}
	applyRequestAuthHeaders(httpReq, req)

	client := verifiedHTTPClient
	if isLocalURL(parsedURL) {
		client = localInsecureHTTPClient
	}
	start := time.Now()
	trace := newTraceRecorder(start)
	httpReq = httpReq.WithContext(trace.withContext(ctx))
	resp, err := client.Do(httpReq)
	if err != nil {
		return Response{}, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	doneAt := time.Now()
	body := string(raw)
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "json") && len(raw) <= maxPrettyJSONBytes && jsonDepthWithin(raw, maxPrettyJSONDepth) {
		var pretty bytes.Buffer
		if json.Indent(&pretty, raw, "", "  ") == nil {
			body = pretty.String()
		}
	}
	setCookies := ExtractSetCookieLines(resp.Header)
	hdrs := make(map[string]string, len(resp.Header))
	for k, v := range resp.Header {
		hdrs[k] = strings.Join(v, ", ")
	}
	return Response{
		Status:     resp.StatusCode,
		StatusText: resp.Status,
		DurationMs: doneAt.Sub(start).Milliseconds(),
		Headers:    hdrs,
		Body:       body,
		Timings:    trace.finalize(doneAt),
	}, setCookies, nil
}

func applyRequestAuthHeaders(httpReq *http.Request, req Request) {
	switch strings.ToLower(strings.TrimSpace(req.AuthType)) {
	case "bearer":
		if req.AuthToken != "" {
			httpReq.Header.Set("Authorization", "Bearer "+req.AuthToken)
		}
	case "basic":
		if req.AuthUser != "" || req.AuthToken != "" {
			token := base64.StdEncoding.EncodeToString([]byte(req.AuthUser + ":" + req.AuthToken))
			httpReq.Header.Set("Authorization", "Basic "+token)
		}
	case "api-key":
		if req.AuthToken != "" {
			hdr := strings.TrimSpace(req.AuthHeader)
			if hdr == "" {
				hdr = "X-Api-Key"
			}
			httpReq.Header.Set(hdr, req.AuthToken)
		}
	}
}

// CollectionStep describes one sequential request step inside a Collection Runner execution.
type CollectionStep struct {
	RequestID  string          `json:"requestId"`
	Name       string          `json:"name"`
	Request    Request         `json:"request"`
	Extractors []ExtractorRule `json:"extractors,omitempty"`
	Assertions []AssertionRule `json:"assertions,omitempty"`
}

// CollectionStepResult records the outcome of executing one CollectionStep.
type CollectionStepResult struct {
	Index           int               `json:"index"`
	RequestID       string            `json:"requestId"`
	Name            string            `json:"name"`
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	Status          int               `json:"status"`
	DurationMs      int64             `json:"durationMs"`
	Passed          bool              `json:"passed"`
	Error           string            `json:"error,omitempty"`
	Assertions      []AssertionResult `json:"assertions,omitempty"`
	PublicExtracted map[string]string `json:"publicExtracted,omitempty"`
}

// CollectionRunResult aggregates all step outcomes for a sequential collection run.
type CollectionRunResult struct {
	CollectionID     string                 `json:"collectionId"`
	CollectionName   string                 `json:"collectionName"`
	EnvironmentID    string                 `json:"environmentId,omitempty"`
	TotalSteps       int                    `json:"totalSteps"`
	ExecutedSteps    int                    `json:"executedSteps"`
	PassedSteps      int                    `json:"passedSteps"`
	FailedSteps      int                    `json:"failedSteps"`
	TotalAssertions  int                    `json:"totalAssertions"`
	PassedAssertions int                    `json:"passedAssertions"`
	FailedAssertions int                    `json:"failedAssertions"`
	DurationMs       int64                  `json:"durationMs"`
	Aborted          bool                   `json:"aborted,omitempty"`
	Steps            []CollectionStepResult `json:"steps"`
}

// CollectionRunOptions configures sequential execution, environment variables, and callbacks.
type CollectionRunOptions struct {
	CollectionID   string
	CollectionName string
	EnvironmentID  string
	EnvVars        map[string]string
	SessionVars    map[string]string
	StopOnError    bool
	MaxSteps       int
	OnStepComplete func(step CollectionStepResult)
}

// StepExecutor sends one HTTP request (defaults to SendWithContext when nil).
type StepExecutor func(ctx context.Context, req Request) (Response, error)

// RunCollection executes steps sequentially, chaining extracted variables into rolling sessionVars
// while redacting any sensitive extracted values from PublicExtracted, and evaluates assertions per step.
// Returns the aggregate result and the updated rolling session variables map.
func RunCollection(
	ctx context.Context,
	steps []CollectionStep,
	opts CollectionRunOptions,
	execFn StepExecutor,
) (CollectionRunResult, map[string]string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if execFn == nil {
		execFn = SendWithContext
	}
	capSteps := opts.MaxSteps
	if capSteps <= 0 || capSteps > maxCollectionRunSteps {
		capSteps = maxCollectionRunSteps
	}
	bounded := steps
	if len(bounded) > capSteps {
		bounded = bounded[:capSteps]
	}

	rollingSession := make(map[string]string, len(opts.SessionVars))
	maps.Copy(rollingSession, opts.SessionVars)

	startAll := time.Now()
	out := CollectionRunResult{
		CollectionID:   opts.CollectionID,
		CollectionName: opts.CollectionName,
		EnvironmentID:  opts.EnvironmentID,
		TotalSteps:     len(bounded),
		Steps:          make([]CollectionStepResult, 0, len(bounded)),
	}

	for idx, step := range bounded {
		if err := ctx.Err(); err != nil {
			out.Aborted = true
			break
		}

		interp := InterpolateRequest(step.Request, opts.EnvVars, rollingSession)
		method := strings.ToUpper(strings.TrimSpace(step.Request.Method))
		if method == "" {
			method = "GET"
		}
		stepRes := CollectionStepResult{
			Index:     idx,
			RequestID: step.RequestID,
			Name:      step.Name,
			Method:    method,
			// Keep uninterpolated URL template so secret variables are never surfaced in run output.
			URL: step.Request.URL,
		}

		stepStart := time.Now()
		resp, err := execFn(ctx, interp.Request)
		stepRes.DurationMs = time.Since(stepStart).Milliseconds()
		out.ExecutedSteps++

		if err != nil {
			stepRes.Error = store.Redact(err.Error())
			stepRes.Passed = false
			out.FailedSteps++
			out.Steps = append(out.Steps, stepRes)
			if opts.OnStepComplete != nil {
				opts.OnStepComplete(stepRes)
			}
			if opts.StopOnError {
				out.Aborted = true
				break
			}
			continue
		}

		stepRes.Status = resp.Status
		if resp.DurationMs > 0 {
			stepRes.DurationMs = resp.DurationMs
		}

		// Extract variables into rolling sessionVars; mask secret keys in PublicExtracted.
		if len(step.Extractors) > 0 {
			rawExtracted := EvaluateExtractors(resp, step.Extractors)
			secretByName := make(map[string]bool, len(step.Extractors))
			for _, ex := range step.Extractors {
				if ex.IsSecret || IsSecretVarName(ex.TargetVar) {
					secretByName[strings.TrimSpace(ex.TargetVar)] = true
				}
			}
			if len(rawExtracted) > 0 {
				stepRes.PublicExtracted = make(map[string]string, len(rawExtracted))
				for k, v := range rawExtracted {
					rollingSession[k] = v
					if secretByName[k] || IsSecretVarName(k) {
						stepRes.PublicExtracted[k] = "[REDACTED]"
					} else {
						stepRes.PublicExtracted[k] = v
					}
				}
			}
		}

		// Evaluate assertions.
		allPassed := resp.Status >= 200 && resp.Status < 400
		if len(step.Assertions) > 0 {
			aResults := EvaluateAssertions(resp, step.Assertions)
			stepRes.Assertions = aResults
			allPassed = true
			for _, ar := range aResults {
				out.TotalAssertions++
				if ar.Passed {
					out.PassedAssertions++
				} else {
					out.FailedAssertions++
					allPassed = false
				}
			}
		}

		stepRes.Passed = allPassed
		if allPassed {
			out.PassedSteps++
		} else {
			out.FailedSteps++
		}
		out.Steps = append(out.Steps, stepRes)
		if opts.OnStepComplete != nil {
			opts.OnStepComplete(stepRes)
		}
		if !allPassed && opts.StopOnError {
			out.Aborted = true
			break
		}
	}

	out.DurationMs = time.Since(startAll).Milliseconds()
	return out, rollingSession
}
