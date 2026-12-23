package httpclient

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeAndIntrospectGraphQLSchema(t *testing.T) {
	payload := `{
		"data": {
			"__schema": {
				"queryType": {"name": "RootQuery"},
				"mutationType": {"name": "RootMutation"},
				"types": [
					{"name": "__Schema", "kind": "OBJECT", "fields": [{"name": "types"}]},
					{"name": "String", "kind": "SCALAR", "fields": null},
					{"name": "RootQuery", "kind": "OBJECT", "fields": [{"name": "users"}, {"name": "health"}]},
					{"name": "RootMutation", "kind": "OBJECT", "fields": [{"name": "createUser"}]},
					{"name": "User", "kind": "OBJECT", "fields": [{"name": "id"}, {"name": "email"}]}
				]
			}
		}
	}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	summary, err := IntrospectGraphQLSchema(srv.URL, nil)
	if err != nil {
		t.Fatalf("IntrospectGraphQLSchema: %v", err)
	}
	if len(summary.QueryFields) != 2 || summary.QueryFields[0] != "health" || summary.QueryFields[1] != "users" {
		t.Fatalf("unexpected queryFields: %+v", summary.QueryFields)
	}
	if len(summary.MutationFields) != 1 || summary.MutationFields[0] != "createUser" {
		t.Fatalf("unexpected mutationFields: %+v", summary.MutationFields)
	}
	if len(summary.Types) != 3 {
		t.Fatalf("expected 3 non-scalar non-internal types, got %+v", summary.Types)
	}

	// GraphQL error payload with no types should fail cleanly.
	if _, err := NormalizeGraphQLIntrospection(`{"errors":[{"message":"introspection disabled"}]}`); err == nil {
		t.Fatal("expected error for disabled introspection payload")
	}
}
