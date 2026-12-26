package httpclient

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ExtractorRule extracts a value from an HTTP response into a named variable.
type ExtractorRule struct {
	ID         string `json:"id"`
	RequestID  string `json:"requestId"`
	TargetVar  string `json:"targetVar"`
	Source     string `json:"source"` // json | jsonpath | header | regex
	Expression string `json:"expression"`
	IsSecret   bool   `json:"isSecret"`
}

// AssertionRule validates an HTTP response status, header, JSON path, or body substring.
type AssertionRule struct {
	ID        string `json:"id"`
	RequestID string `json:"requestId"`
	Kind      string `json:"kind"`     // status | header | jsonPath | bodyContains
	Target    string `json:"target"`   // header name or JSON dot path
	Operator  string `json:"operator"` // eq | neq | contains | exists
	Expected  string `json:"expected"`
}

// AssertionResult reports the pass/fail outcome of evaluating one AssertionRule.
type AssertionResult struct {
	RuleID  string `json:"ruleId"`
	Passed  bool   `json:"passed"`
	Actual  string `json:"actual"`
	Message string `json:"message"`
}

// WebhookForwardRule auto-replays matching webhook events to a local .test / loopback URL.
type WebhookForwardRule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	PathPrefix  string `json:"pathPrefix"`
	HeaderName  string `json:"headerName,omitempty"`
	HeaderValue string `json:"headerValue,omitempty"`
	TargetURL   string `json:"targetUrl"`
	Enabled     bool   `json:"enabled"`
}

// IsLocalTargetURL reports whether rawURL resolves strictly to a loopback or *.test host.
func IsLocalTargetURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return isLocalURL(u)
}

func resolveJSONDotPath(body, expr string) (string, bool) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" || strings.TrimSpace(expr) == "" {
		return "", false
	}
	var root any
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
		return "", false
	}
	cur := root
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(expr), "$."), ".")
	for _, p := range parts {
		if p == "" {
			continue
		}
		switch node := cur.(type) {
		case map[string]any:
			val, ok := node[p]
			if !ok {
				return "", false
			}
			cur = val
		case []any:
			idx, err := strconv.Atoi(p)
			if err != nil || idx < 0 || idx >= len(node) {
				return "", false
			}
			cur = node[idx]
		default:
			return "", false
		}
	}
	if cur == nil {
		return "", true
	}
	switch v := cur.(type) {
	case string:
		return v, true
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10), true
		}
		return strconv.FormatFloat(v, 'g', -1, 64), true
	case bool:
		return strconv.FormatBool(v), true
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "", false
		}
		return string(b), true
	}
}

func lookupHeaderCI(headers map[string]string, name string) (string, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	for k, v := range headers {
		if strings.ToLower(strings.TrimSpace(k)) == want {
			return v, true
		}
	}
	return "", false
}

// EvaluateExtractors runs all extraction rules against resp and returns matched variable values.
func EvaluateExtractors(resp Response, rules []ExtractorRule) map[string]string {
	out := make(map[string]string)
	boundedBody := resp.Body
	if len(boundedBody) > maxExtractorBodyBytes {
		boundedBody = boundedBody[:maxExtractorBodyBytes]
	}
	for _, r := range rules {
		vName := strings.TrimSpace(r.TargetVar)
		if vName == "" {
			continue
		}
		var val string
		var ok bool
		switch strings.ToLower(strings.TrimSpace(r.Source)) {
		case "header":
			val, ok = lookupHeaderCI(resp.Headers, r.Expression)
		case "regex":
			expr := strings.TrimSpace(r.Expression)
			if expr != "" && len(expr) <= maxExtractorRegexLen {
				if re, err := regexp.Compile(expr); err == nil {
					if m := re.FindStringSubmatch(boundedBody); len(m) >= 2 {
						val, ok = m[1], true
					} else if len(m) == 1 {
						val, ok = m[0], true
					}
				}
			}
		default: // json | jsonpath
			if v, matched, err := resolveJSONBracketPath(boundedBody, r.Expression); err == nil && matched {
				val, ok = v, true
			} else {
				val, ok = resolveJSONDotPath(boundedBody, r.Expression)
			}
		}
		if ok {
			out[vName] = val
		}
	}
	return out
}

// EvaluateAssertions checks all assertion rules against resp.
func EvaluateAssertions(resp Response, rules []AssertionRule) []AssertionResult {
	results := make([]AssertionResult, 0, len(rules))
	for _, r := range rules {
		var actual string
		var found bool
		switch strings.ToLower(strings.TrimSpace(r.Kind)) {
		case "status":
			actual = strconv.Itoa(resp.Status)
			found = true
		case "header":
			actual, found = lookupHeaderCI(resp.Headers, r.Target)
		case "jsonpath":
			actual, found = resolveJSONDotPath(resp.Body, r.Target)
		case "bodycontains":
			actual = resp.Body
			found = strings.Contains(resp.Body, r.Expected)
		default:
			results = append(results, AssertionResult{RuleID: r.ID, Passed: false, Message: "unknown assertion kind: " + r.Kind})
			continue
		}

		passed := false
		op := strings.ToLower(strings.TrimSpace(r.Operator))
		if op == "" {
			op = "eq"
		}
		if strings.EqualFold(r.Kind, "bodyContains") {
			passed = found
		} else {
			switch op {
			case "exists":
				passed = found
			case "eq":
				passed = found && actual == r.Expected
			case "neq":
				passed = !found || actual != r.Expected
			case "contains":
				passed = found && strings.Contains(actual, r.Expected)
			default:
				passed = false
			}
		}
		msg := "passed"
		if !passed {
			msg = fmt.Sprintf("expected %s %s %q, got %q", r.Kind, op, r.Expected, actual)
		}
		results = append(results, AssertionResult{
			RuleID:  r.ID,
			Passed:  passed,
			Actual:  actual,
			Message: msg,
		})
	}
	return results
}

// MatchWebhookForwardRules returns enabled rules matching ev whose TargetURL is strictly local.
func MatchWebhookForwardRules(ev WebhookEvent, rules []WebhookForwardRule) []WebhookForwardRule {
	var matched []WebhookForwardRule
	for _, r := range rules {
		if !r.Enabled || !IsLocalTargetURL(r.TargetURL) {
			continue
		}
		if prefix := strings.TrimSpace(r.PathPrefix); prefix != "" && !strings.HasPrefix(ev.Path, prefix) {
			continue
		}
		if hn := strings.TrimSpace(r.HeaderName); hn != "" {
			hv, ok := lookupHeaderCI(ev.Headers, hn)
			if !ok {
				continue
			}
			if want := strings.TrimSpace(r.HeaderValue); want != "" && hv != want {
				continue
			}
		}
		matched = append(matched, r)
	}
	return matched
}
