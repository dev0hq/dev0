package httpclient

import (
	"maps"
	"sort"
	"strings"
)

// MaxInterpolatedBytes caps any single interpolated string to prevent memory exhaustion
// from pathological templates or very large variable values.
const MaxInterpolatedBytes = 4 << 20 // 4 MiB

var secretVarKeywords = []string{
	"token",
	"secret",
	"password",
	"passwd",
	"api_key",
	"apikey",
	"auth",
	"bearer",
	"credential",
	"cookie",
}

// IsSecretVarName reports whether a variable or header name should be treated as sensitive
// and never persisted in plaintext to history or SQLite.
func IsSecretVarName(name string) bool {
	low := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), "-", "_")
	if low == "" {
		return false
	}
	for _, kw := range secretVarKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// MergeVars merges environment variables and ephemeral session variables into a new map.
// Ephemeral sessionVars take precedence over persisted envVars.
func MergeVars(envVars, sessionVars map[string]string) map[string]string {
	merged := make(map[string]string, len(envVars)+len(sessionVars))
	for k, v := range envVars {
		if name := strings.TrimSpace(k); name != "" {
			merged[name] = v
		}
	}
	for k, v := range sessionVars {
		if name := strings.TrimSpace(k); name != "" {
			merged[name] = v
		}
	}
	return merged
}

// InterpolateString performs single-pass {{var}} template substitution in O(n) time.
// Unknown placeholders, empty placeholders, and malformed delimiters are left verbatim.
// Inserted values are never re-scanned, preventing recursive expansion loops.
// It returns the interpolated string, whether any secret variable was substituted,
// and the list of substituted variable names (unsorted, may contain duplicates if repeated).
func InterpolateString(input string, vars map[string]string) (string, bool, []string) {
	if len(vars) == 0 || !strings.Contains(input, "{{") {
		return input, false, nil
	}

	var (
		b          strings.Builder
		secretUsed bool
		usedKeys   []string
	)
	b.Grow(min(len(input), MaxInterpolatedBytes))

	appendCapped := func(s string) bool {
		rem := MaxInterpolatedBytes - b.Len()
		if rem <= 0 {
			return false
		}
		if len(s) > rem {
			b.WriteString(s[:rem])
			return false
		}
		b.WriteString(s)
		return true
	}

	i := 0
	n := len(input)
	for i < n {
		openIdx := strings.Index(input[i:], "{{")
		if openIdx < 0 {
			appendCapped(input[i:])
			break
		}
		openPos := i + openIdx
		if !appendCapped(input[i:openPos]) {
			break
		}

		// Scan for the closing "}}" without crossing another "{{".
		searchStart := openPos + 2
		closeRel := strings.Index(input[searchStart:], "}}")
		if closeRel < 0 {
			// No closing delimiter; emit the remainder verbatim.
			appendCapped(input[openPos:])
			break
		}
		closePos := searchStart + closeRel

		// If another "{{" appears before "}}", emit up to the inner "{{" verbatim
		// and continue scanning from the inner "{{".
		if nestedRel := strings.Index(input[searchStart:closePos], "{{"); nestedRel >= 0 {
			nextOpen := searchStart + nestedRel
			if !appendCapped(input[openPos:nextOpen]) {
				break
			}
			i = nextOpen
			continue
		}

		rawName := input[searchStart:closePos]
		varName := strings.TrimSpace(rawName)
		if varName != "" {
			if val, ok := vars[varName]; ok {
				if IsSecretVarName(varName) {
					secretUsed = true
				}
				usedKeys = append(usedKeys, varName)
				if !appendCapped(val) {
					break
				}
				i = closePos + 2
				continue
			}
		}

		// Unknown or empty placeholder: preserve verbatim.
		if !appendCapped(input[openPos : closePos+2]) {
			break
		}
		i = closePos + 2
	}

	return b.String(), secretUsed, usedKeys
}

// InterpolateResult captures a cloned, interpolated Request and metadata about substitutions.
type InterpolateResult struct {
	Request           Request
	SecretSubstituted bool
	SubstitutedVars   []string
}

// InterpolateRequest resolves {{var}} templates across URL, Headers, Body, AuthUser, AuthToken,
// AuthHeader, and Multipart fields using merged envVars + sessionVars (sessionVars override envVars).
// The input Request and its maps are never mutated.
func InterpolateRequest(req Request, envVars, sessionVars map[string]string) InterpolateResult {
	merged := MergeVars(envVars, sessionVars)
	out := req
	if req.Headers != nil {
		out.Headers = maps.Clone(req.Headers)
	}
	if req.Multipart != nil {
		out.Multipart = maps.Clone(req.Multipart)
	}

	if len(merged) == 0 {
		return InterpolateResult{Request: out}
	}

	var (
		secretUsed bool
		usedSet    = make(map[string]struct{})
	)
	record := func(sec bool, keys []string) {
		if sec {
			secretUsed = true
		}
		for _, k := range keys {
			usedSet[k] = struct{}{}
		}
	}

	var sec bool
	var keys []string

	out.URL, sec, keys = InterpolateString(out.URL, merged)
	record(sec, keys)

	out.Body, sec, keys = InterpolateString(out.Body, merged)
	record(sec, keys)

	out.AuthUser, sec, keys = InterpolateString(out.AuthUser, merged)
	record(sec, keys)

	out.AuthToken, sec, keys = InterpolateString(out.AuthToken, merged)
	record(sec, keys)

	out.AuthHeader, sec, keys = InterpolateString(out.AuthHeader, merged)
	record(sec, keys)

	if len(out.Headers) > 0 {
		hdrs := make(map[string]string, len(out.Headers))
		for k, v := range out.Headers {
			nv, hSec, hKeys := InterpolateString(v, merged)
			record(hSec, hKeys)
			hdrs[k] = nv
		}
		out.Headers = hdrs
	}

	if len(out.Multipart) > 0 {
		mp := make(map[string]string, len(out.Multipart))
		for k, v := range out.Multipart {
			nv, mSec, mKeys := InterpolateString(v, merged)
			record(mSec, mKeys)
			mp[k] = nv
		}
		out.Multipart = mp
	}

	var substituted []string
	if len(usedSet) > 0 {
		substituted = make([]string, 0, len(usedSet))
		for k := range usedSet {
			substituted = append(substituted, k)
		}
		sort.Strings(substituted)
	}

	return InterpolateResult{
		Request:           out,
		SecretSubstituted: secretUsed,
		SubstitutedVars:   substituted,
	}
}
