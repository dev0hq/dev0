package httpclient

import (
	"encoding/json"
	"fmt"
	"strings"
)

// GraphQLRequest defines a GraphQL HTTP POST request.
type GraphQLRequest struct {
	URL           string            `json:"url"`
	Query         string            `json:"query"`
	Variables     string            `json:"variables,omitempty"`
	OperationName string            `json:"operationName,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	AuthType      string            `json:"authType,omitempty"`
	AuthUser      string            `json:"authUser,omitempty"`
	AuthToken     string            `json:"authToken,omitempty"`
	AuthHeader    string            `json:"authHeader,omitempty"`
	TimeoutSec    int               `json:"timeoutSec,omitempty"`
}

// GraphQLTypeSummary summarizes one GraphQL schema type returned by introspection.
type GraphQLTypeSummary struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Fields []string `json:"fields,omitempty"`
}

const introspectionQuery = `query Introspect { __schema { types { kind name fields { name } } } }`

// SendGraphQL executes a GraphQL query/mutation over HTTP POST and returns the formatted Response.
func SendGraphQL(req GraphQLRequest) (Response, error) {
	if strings.TrimSpace(req.URL) == "" {
		return Response{}, fmt.Errorf("GraphQL endpoint URL is required")
	}
	if strings.TrimSpace(req.Query) == "" {
		return Response{}, fmt.Errorf("GraphQL query is required")
	}
	payload := map[string]any{
		"query": req.Query,
	}
	if op := strings.TrimSpace(req.OperationName); op != "" {
		payload["operationName"] = op
	}
	if varsRaw := strings.TrimSpace(req.Variables); varsRaw != "" {
		var varsObj any
		if err := json.Unmarshal([]byte(varsRaw), &varsObj); err != nil {
			return Response{}, fmt.Errorf("invalid GraphQL variables JSON: %w", err)
		}
		payload["variables"] = varsObj
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return Response{}, err
	}
	headers := make(map[string]string, len(req.Headers)+2)
	for k, v := range req.Headers {
		headers[k] = v
	}
	headers["Content-Type"] = "application/json"
	if headers["Accept"] == "" {
		headers["Accept"] = "application/json"
	}
	return Send(Request{
		Method:     "POST",
		URL:        req.URL,
		Headers:    headers,
		Body:       string(bodyBytes),
		TimeoutSec: req.TimeoutSec,
		AuthType:   req.AuthType,
		AuthUser:   req.AuthUser,
		AuthToken:  req.AuthToken,
		AuthHeader: req.AuthHeader,
	})
}

// IntrospectGraphQL fetches a compact schema type/field summary from a GraphQL endpoint.
func IntrospectGraphQL(rawURL string, headers map[string]string) ([]GraphQLTypeSummary, error) {
	resp, err := SendGraphQL(GraphQLRequest{
		URL:     rawURL,
		Query:   introspectionQuery,
		Headers: headers,
	})
	if err != nil {
		return nil, err
	}
	if resp.Status >= 300 {
		return nil, fmt.Errorf("introspection failed: HTTP %d %s", resp.Status, resp.StatusText)
	}
	var parsed struct {
		Data struct {
			Schema struct {
				Types []struct {
					Name   string `json:"name"`
					Kind   string `json:"kind"`
					Fields []struct {
						Name string `json:"name"`
					} `json:"fields"`
				} `json:"types"`
			} `json:"__schema"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &parsed); err != nil {
		return nil, fmt.Errorf("parse introspection response: %w", err)
	}
	out := make([]GraphQLTypeSummary, 0, len(parsed.Data.Schema.Types))
	for _, t := range parsed.Data.Schema.Types {
		if t.Name == "" || strings.HasPrefix(t.Name, "__") {
			continue
		}
		if t.Kind == "SCALAR" {
			continue
		}
		fields := make([]string, 0, len(t.Fields))
		for _, f := range t.Fields {
			if f.Name != "" {
				fields = append(fields, f.Name)
			}
		}
		out = append(out, GraphQLTypeSummary{Name: t.Name, Kind: t.Kind, Fields: fields})
	}
	return out, nil
}
