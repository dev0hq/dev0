package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

// #nosec G101 -- Display placeholder masking redacted secret values.
const httpSecretPlaceholder = "••••••••"

type httpRequestSecretBundle struct {
	AuthUser  string            `json:"authUser,omitempty"`
	AuthToken string            `json:"authToken,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Multipart map[string]string `json:"multipart,omitempty"`
}

func isRedactionPlaceholder(v string) bool {
	t := strings.TrimSpace(v)
	return t == "" || t == "[REDACTED]" || t == httpSecretPlaceholder
}

func loadHTTPRequestSecrets(deps Deps, secretRef string) httpRequestSecretBundle {
	if strings.TrimSpace(secretRef) == "" || deps.Secrets == nil {
		return httpRequestSecretBundle{}
	}
	raw, err := deps.Secrets.Get(strings.TrimSpace(secretRef))
	if err != nil || strings.TrimSpace(raw) == "" {
		return httpRequestSecretBundle{}
	}
	var b httpRequestSecretBundle
	if json.Unmarshal([]byte(raw), &b) != nil {
		return httpRequestSecretBundle{}
	}
	return b
}

// persistHTTPRequestSecrets stores sensitive auth/header/multipart values in the OS keyring
// under a SecretRef and returns a scrubbed Request containing zero plaintext secrets for SQLite.
func persistHTTPRequestSecrets(deps Deps, existingRef string, req httpclient.Request) (httpclient.Request, error) {
	ref := strings.TrimSpace(existingRef)
	if ref == "" {
		ref = strings.TrimSpace(req.SecretRef)
	}
	bundle := loadHTTPRequestSecrets(deps, ref)
	if bundle.Headers == nil {
		bundle.Headers = make(map[string]string)
	}
	if bundle.Multipart == nil {
		bundle.Multipart = make(map[string]string)
	}

	out := req
	// Auth secrets
	if !isRedactionPlaceholder(req.AuthToken) {
		bundle.AuthToken = req.AuthToken
	}
	if strings.EqualFold(strings.TrimSpace(req.AuthType), "basic") {
		if !isRedactionPlaceholder(req.AuthUser) {
			bundle.AuthUser = req.AuthUser
		}
		out.AuthUser = ""
	}
	if strings.EqualFold(strings.TrimSpace(req.AuthType), "none") || strings.TrimSpace(req.AuthType) == "" {
		bundle.AuthToken = ""
		bundle.AuthUser = ""
	}
	out.AuthToken = ""

	// Sensitive headers
	secretHeaderSet := make(map[string]struct{})
	if req.Headers != nil {
		hdrs := make(map[string]string, len(req.Headers))
		for k, v := range req.Headers {
			if isSensitiveHTTPKey(k) {
				if !isRedactionPlaceholder(v) {
					bundle.Headers[k] = v
				}
				if bundle.Headers[k] != "" {
					secretHeaderSet[k] = struct{}{}
				}
				hdrs[k] = ""
			} else {
				hdrs[k] = v
			}
		}
		// Prune removed header keys from secret bundle.
		for k := range bundle.Headers {
			if _, stillPresent := req.Headers[k]; !stillPresent {
				delete(bundle.Headers, k)
			}
		}
		out.Headers = hdrs
	} else {
		clear(bundle.Headers)
	}

	// Sensitive multipart fields
	if req.Multipart != nil {
		mp := make(map[string]string, len(req.Multipart))
		for k, v := range req.Multipart {
			if isSensitiveHTTPKey(k) {
				if !isRedactionPlaceholder(v) {
					bundle.Multipart[k] = v
				}
				mp[k] = ""
			} else {
				mp[k] = v
			}
		}
		for k := range bundle.Multipart {
			if _, stillPresent := req.Multipart[k]; !stillPresent {
				delete(bundle.Multipart, k)
			}
		}
		out.Multipart = mp
	} else {
		clear(bundle.Multipart)
	}

	hasSecrets := bundle.AuthToken != "" || bundle.AuthUser != "" || len(bundle.Headers) > 0 || len(bundle.Multipart) > 0
	if hasSecrets && deps.Secrets != nil {
		if ref == "" {
			var err error
			ref, err = store.NewSecretRef("hreqsec")
			if err != nil {
				return httpclient.Request{}, err
			}
		}
		// #nosec G117 -- Stored exclusively in OS keyring via deps.Secrets.Set.
		raw, err := json.Marshal(bundle)
		if err != nil {
			return httpclient.Request{}, err
		}
		if err := deps.Secrets.Set(ref, string(raw)); err != nil {
			return httpclient.Request{}, fmt.Errorf("store HTTP request secrets in OS keyring: %w", err)
		}
		out.SecretRef = ref
	} else {
		if ref != "" && deps.Secrets != nil {
			_ = deps.Secrets.Delete(ref)
		}
		out.SecretRef = ""
	}

	out.HasAuthSecret = bundle.AuthToken != "" || bundle.AuthUser != ""
	if len(secretHeaderSet) > 0 {
		keys := make([]string, 0, len(secretHeaderSet))
		for k := range secretHeaderSet {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out.SecretHeaderKeys = keys
	} else {
		out.SecretHeaderKeys = nil
	}
	return out, nil
}

// hydrateHTTPRequestSecrets fills missing auth/header/multipart secrets from OS keyring before execution.
func hydrateHTTPRequestSecrets(deps Deps, req httpclient.Request) httpclient.Request {
	if strings.TrimSpace(req.SecretRef) == "" || deps.Secrets == nil {
		return req
	}
	bundle := loadHTTPRequestSecrets(deps, req.SecretRef)
	out := req
	if req.Headers != nil {
		out.Headers = maps.Clone(req.Headers)
	}
	if req.Multipart != nil {
		out.Multipart = maps.Clone(req.Multipart)
	}
	if isRedactionPlaceholder(out.AuthToken) && bundle.AuthToken != "" {
		out.AuthToken = bundle.AuthToken
	}
	if strings.EqualFold(strings.TrimSpace(out.AuthType), "basic") && isRedactionPlaceholder(out.AuthUser) && bundle.AuthUser != "" {
		out.AuthUser = bundle.AuthUser
	}
	if len(bundle.Headers) > 0 {
		if out.Headers == nil {
			out.Headers = make(map[string]string, len(bundle.Headers))
		}
		for k, v := range bundle.Headers {
			if cur, exists := out.Headers[k]; !exists || isRedactionPlaceholder(cur) {
				out.Headers[k] = v
			}
		}
	}
	if len(bundle.Multipart) > 0 {
		if out.Multipart == nil {
			out.Multipart = make(map[string]string, len(bundle.Multipart))
		}
		for k, v := range bundle.Multipart {
			if cur, exists := out.Multipart[k]; !exists || isRedactionPlaceholder(cur) {
				out.Multipart[k] = v
			}
		}
	}
	return out
}

func loadHTTPEnvSecrets(deps Deps, secretRef string) map[string]string {
	if strings.TrimSpace(secretRef) == "" || deps.Secrets == nil {
		return nil
	}
	raw, err := deps.Secrets.Get(strings.TrimSpace(secretRef))
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil
	}
	out := make(map[string]string)
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

// persistHTTPEnvSecrets stores secret environment variable values in OS keyring under SecretRef
// and returns a scrubbed HTTPEnvironment with "" values for secret keys (zero plaintext in SQLite).
func persistHTTPEnvSecrets(deps Deps, existingRef string, env HTTPEnvironment) (HTTPEnvironment, error) {
	ref := strings.TrimSpace(existingRef)
	if ref == "" {
		ref = strings.TrimSpace(env.SecretRef)
	}
	existingSecrets := loadHTTPEnvSecrets(deps, ref)
	if existingSecrets == nil {
		existingSecrets = make(map[string]string)
	}
	explicitSecret := make(map[string]bool, len(env.SecretKeys))
	for _, k := range env.SecretKeys {
		if t := strings.TrimSpace(k); t != "" {
			explicitSecret[t] = true
		}
	}

	nextSecrets := make(map[string]string)
	scrubbedVars := make(map[string]string, len(env.Variables))
	secretKeys := make([]string, 0)

	for k, v := range env.Variables {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if explicitSecret[key] || isSensitiveHTTPKey(key) {
			if !isRedactionPlaceholder(v) {
				nextSecrets[key] = v
			} else if prev, ok := existingSecrets[key]; ok && prev != "" {
				nextSecrets[key] = prev
			}
			scrubbedVars[key] = ""
			if nextSecrets[key] != "" {
				secretKeys = append(secretKeys, key)
			}
		} else {
			scrubbedVars[key] = v
		}
	}
	sort.Strings(secretKeys)

	out := env
	out.Variables = scrubbedVars
	out.SecretKeys = secretKeys

	if len(nextSecrets) > 0 && deps.Secrets != nil {
		if ref == "" {
			var err error
			ref, err = store.NewSecretRef("henvsec")
			if err != nil {
				return HTTPEnvironment{}, err
			}
		}
		raw, err := json.Marshal(nextSecrets)
		if err != nil {
			return HTTPEnvironment{}, err
		}
		if err := deps.Secrets.Set(ref, string(raw)); err != nil {
			return HTTPEnvironment{}, fmt.Errorf("store HTTP environment secrets in OS keyring: %w", err)
		}
		out.SecretRef = ref
	} else {
		if ref != "" && deps.Secrets != nil {
			_ = deps.Secrets.Delete(ref)
		}
		out.SecretRef = ""
	}
	return out, nil
}
