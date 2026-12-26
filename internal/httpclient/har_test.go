package httpclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHARImportExportAndRedaction(t *testing.T) {
	redact := func(s string) string {
		return strings.ReplaceAll(s, "sk_live_secret_123456", "[REDACTED]")
	}

	rawHAR := `{
		"log": {
			"version": "1.2",
			"creator": {"name": "browser", "version": "1.0"},
			"entries": [
				{
					"startedDateTime": "2026-12-26T00:00:00Z",
					"time": 42,
					"comment": "Create User",
					"request": {
						"method": "POST",
						"url": "https://api.test/v1/users?token=rawtok&page=2",
						"httpVersion": "HTTP/1.1",
						"cookies": [],
						"headers": [
							{"name": "Authorization", "value": "Bearer supersecret"},
							{"name": "Cookie", "value": "sid=xyz"},
							{"name": "Content-Type", "value": "application/json"},
							{"name": "X-Custom", "value": "sk_live_secret_123456"}
						],
						"queryString": [],
						"postData": {
							"mimeType": "application/json",
							"text": "{\"api_key\":\"sk_live_secret_123456\",\"name\":\"ada\"}"
						},
						"headersSize": -1,
						"bodySize": 40
					},
					"response": {
						"status": 201,
						"statusText": "Created",
						"httpVersion": "HTTP/1.1",
						"cookies": [],
						"headers": [],
						"content": {"size": 0, "mimeType": "application/json"},
						"redirectURL": "",
						"headersSize": -1,
						"bodySize": 0
					}
				}
			]
		}
	}`

	if !LooksLikeHAR(rawHAR) {
		t.Fatal("expected LooksLikeHAR to return true")
	}
	if LooksLikeHAR(`{"openapi":"3.0.3","paths":{}}`) {
		t.Fatal("expected LooksLikeHAR to reject OpenAPI spec")
	}

	col, err := ParseHAR(rawHAR, redact)
	if err != nil {
		t.Fatalf("ParseHAR: %v", err)
	}
	if col.Format != "har_1_2" || len(col.Requests) != 1 {
		t.Fatalf("unexpected imported HAR collection: %+v", col)
	}
	req := col.Requests[0].Request
	if req.Headers["Authorization"] != "" || req.Headers["Cookie"] != "" {
		t.Fatalf("expected sensitive headers scrubbed, got %+v", req.Headers)
	}
	if req.Headers["X-Custom"] != "[REDACTED]" {
		t.Fatalf("expected redacted custom header, got %q", req.Headers["X-Custom"])
	}
	if strings.Contains(req.URL, "rawtok") || strings.Contains(req.Body, "sk_live_secret_123456") {
		t.Fatalf("secret leaked in parsed HAR request: url=%q body=%q", req.URL, req.Body)
	}

	exported, err := ExportHAR("My API", []ImportedRequest{
		{
			Name:   "Auth Call",
			Folder: "users",
			Request: Request{
				Method: "POST",
				URL:    "https://api.test/login?api_key=abc123",
				Headers: map[string]string{
					"Authorization": "Bearer live_tok",
					"Content-Type":  "application/json",
				},
				Body: `{"note":"sk_live_secret_123456"}`,
			},
		},
	}, redact)
	if err != nil {
		t.Fatalf("ExportHAR: %v", err)
	}
	if strings.Contains(exported, "live_tok") || strings.Contains(exported, "abc123") || strings.Contains(exported, "sk_live_secret_123456") {
		t.Fatalf("secret leaked in ExportHAR output: %s", exported)
	}
	var parsed HARArchive
	if err := json.Unmarshal([]byte(exported), &parsed); err != nil {
		t.Fatalf("exported HAR is invalid JSON: %v", err)
	}
	if parsed.Log.Version != "1.2" || len(parsed.Log.Entries) != 1 {
		t.Fatalf("unexpected HAR metadata: %+v", parsed.Log)
	}
}

func TestMultipartFileUploadAndSetCookies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f, fh, err := r.FormFile("avatar")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer func() { _ = f.Close() }()
		data, _ := io.ReadAll(f)
		http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "s3cr3t", HttpOnly: true, Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "theme", Value: "graphite", Path: "/"})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"title":    r.FormValue("title"),
			"filename": fh.Filename,
			"content":  string(data),
		})
	}))
	defer srv.Close()

	resp, setCookies, err := SendWithSetCookies(context.Background(), Request{
		Method:    http.MethodPost,
		URL:       srv.URL + "/upload",
		Multipart: map[string]string{"title": "Profile"},
	}, []MultipartFile{
		{
			Field:         "avatar",
			Filename:      "../../evil/avatar.txt",
			ContentType:   "text/plain",
			ContentBase64: base64.StdEncoding.EncodeToString([]byte("hello-multipart")),
		},
	})
	if err != nil {
		t.Fatalf("SendWithSetCookies: %v", err)
	}
	if resp.Status != 200 || !strings.Contains(resp.Body, `"filename": "avatar.txt"`) || !strings.Contains(resp.Body, "hello-multipart") {
		t.Fatalf("unexpected multipart response: status=%d body=%s", resp.Status, resp.Body)
	}
	if len(setCookies) != 2 {
		t.Fatalf("expected 2 Set-Cookie headers, got %v", setCookies)
	}
}

func TestHARCreatorVersionAndMultipartPathSanitization(t *testing.T) {
	origVer := getHARCreatorVersion()
	t.Cleanup(func() { SetHARCreatorVersion(origVer) })
	if origVer == "7" || origVer == "" {
		t.Fatalf("expected updated HAR creator version, got %q", origVer)
	}
	SetHARCreatorVersion("8.3.0")

	rawHAR := `{
		"log": {
			"version": "1.2",
			"entries": [{
				"request": {
					"method": "POST",
					"url": "https://app.test/upload",
					"headers": [],
					"postData": {
						"mimeType": "multipart/form-data",
						"params": [
							{"name": "key", "fileName": "/home/alice/.ssh/id_rsa"},
							{"name": "winfile", "fileName": "C:\\Users\\alice\\secret.pem"},
							{"name": "atval", "value": "@/etc/passwd"}
						]
					}
				}
			}]
		}
	}`
	col, err := ParseHAR(rawHAR, nil)
	if err != nil {
		t.Fatalf("ParseHAR: %v", err)
	}
	mp := col.Requests[0].Request.Multipart
	if mp["key"] != "@id_rsa" || mp["winfile"] != "@secret.pem" || mp["atval"] != "@passwd" {
		t.Fatalf("expected sanitized basenames in parsed HAR multipart, got %+v", mp)
	}

	exported, err := ExportHAR("Test", []ImportedRequest{{
		Name: "Upload",
		Request: Request{
			Method:    "POST",
			URL:       "https://app.test/upload",
			Multipart: map[string]string{"doc": "@/Users/bob/private/report.pdf"},
		},
	}}, nil)
	if err != nil {
		t.Fatalf("ExportHAR: %v", err)
	}
	if strings.Contains(exported, "/Users/bob") {
		t.Fatalf("ExportHAR leaked local path: %s", exported)
	}
	if !strings.Contains(exported, `"@report.pdf"`) {
		t.Fatalf("expected sanitized @report.pdf in HAR export: %s", exported)
	}
	var archive HARArchive
	if err := json.Unmarshal([]byte(exported), &archive); err != nil {
		t.Fatalf("unmarshal HAR: %v", err)
	}
	if archive.Log.Creator.Version != "8.3.0" {
		t.Fatalf("expected creator.version=8.3.0, got %q", archive.Log.Creator.Version)
	}
}
