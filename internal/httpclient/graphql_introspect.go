package httpclient

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// GraphQLSchemaSummary provides a normalized overview of a GraphQL schema's root
// query/mutation fields and non-scalar user types.
type GraphQLSchemaSummary struct {
	QueryFields    []string             `json:"queryFields"`
	MutationFields []string             `json:"mutationFields"`
	Types          []GraphQLTypeSummary `json:"types"`
}

// StandardIntrospectionQuery fetches root operation type names plus non-internal type fields.
const StandardIntrospectionQuery = `query IntrospectSchema {
  __schema {
    queryType { name }
    mutationType { name }
    types {
      kind
      name
      fields { name }
    }
  }
}`

// NormalizeGraphQLIntrospection transforms a raw GraphQL introspection JSON response
// into a deterministic, concise GraphQLSchemaSummary.
func NormalizeGraphQLIntrospection(body string) (GraphQLSchemaSummary, error) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return GraphQLSchemaSummary{}, fmt.Errorf("empty GraphQL introspection response")
	}
	var parsed struct {
		Data struct {
			Schema struct {
				QueryType *struct {
					Name string `json:"name"`
				} `json:"queryType"`
				MutationType *struct {
					Name string `json:"name"`
				} `json:"mutationType"`
				Types []struct {
					Name   string `json:"name"`
					Kind   string `json:"kind"`
					Fields []struct {
						Name string `json:"name"`
					} `json:"fields"`
				} `json:"types"`
			} `json:"__schema"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return GraphQLSchemaSummary{}, fmt.Errorf("parse introspection JSON: %w", err)
	}
	if len(parsed.Data.Schema.Types) == 0 && len(parsed.Errors) > 0 {
		return GraphQLSchemaSummary{}, fmt.Errorf("GraphQL introspection error: %s", parsed.Errors[0].Message)
	}

	queryTypeName := "Query"
	if parsed.Data.Schema.QueryType != nil && strings.TrimSpace(parsed.Data.Schema.QueryType.Name) != "" {
		queryTypeName = strings.TrimSpace(parsed.Data.Schema.QueryType.Name)
	}
	mutationTypeName := "Mutation"
	if parsed.Data.Schema.MutationType != nil && strings.TrimSpace(parsed.Data.Schema.MutationType.Name) != "" {
		mutationTypeName = strings.TrimSpace(parsed.Data.Schema.MutationType.Name)
	}

	summary := GraphQLSchemaSummary{
		QueryFields:    []string{},
		MutationFields: []string{},
		Types:          make([]GraphQLTypeSummary, 0, len(parsed.Data.Schema.Types)),
	}
	for _, t := range parsed.Data.Schema.Types {
		name := strings.TrimSpace(t.Name)
		if name == "" || strings.HasPrefix(name, "__") || t.Kind == "SCALAR" {
			continue
		}
		fields := make([]string, 0, len(t.Fields))
		for _, f := range t.Fields {
			if fn := strings.TrimSpace(f.Name); fn != "" {
				fields = append(fields, fn)
			}
		}
		sort.Strings(fields)
		if name == queryTypeName {
			summary.QueryFields = append([]string(nil), fields...)
		} else if name == mutationTypeName {
			summary.MutationFields = append([]string(nil), fields...)
		}
		summary.Types = append(summary.Types, GraphQLTypeSummary{
			Name:   name,
			Kind:   t.Kind,
			Fields: fields,
		})
	}
	sort.Slice(summary.Types, func(i, j int) bool {
		return summary.Types[i].Name < summary.Types[j].Name
	})
	return summary, nil
}

// IntrospectGraphQLSchema executes StandardIntrospectionQuery against rawURL and
// returns a normalized GraphQLSchemaSummary.
func IntrospectGraphQLSchema(rawURL string, headers map[string]string) (GraphQLSchemaSummary, error) {
	resp, err := SendGraphQL(GraphQLRequest{
		URL:     rawURL,
		Query:   StandardIntrospectionQuery,
		Headers: headers,
	})
	if err != nil {
		return GraphQLSchemaSummary{}, err
	}
	if resp.Status >= 300 {
		return GraphQLSchemaSummary{}, fmt.Errorf("introspection failed: HTTP %d %s", resp.Status, resp.StatusText)
	}
	return NormalizeGraphQLIntrospection(resp.Body)
}
