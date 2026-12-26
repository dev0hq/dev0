package httpclient

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRunCollectionRedactsStepErrors(t *testing.T) {
	steps := []CollectionStep{
		{
			RequestID: "r1",
			Name:      "fail",
			Request:   Request{Method: "GET", URL: "https://example.test/api"},
		},
	}
	res, _ := RunCollection(context.Background(), steps, CollectionRunOptions{
		CollectionID:   "c1",
		CollectionName: "Test",
	}, func(context.Context, Request) (Response, error) {
		return Response{}, errors.New("dial failed for redis://:hunter2@127.0.0.1:6379 with Authorization: Token tok_secret_123")
	})
	if len(res.Steps) != 1 || res.Steps[0].Passed {
		t.Fatalf("expected 1 failed step, got %+v", res.Steps)
	}
	errMsg := res.Steps[0].Error
	if strings.Contains(errMsg, "hunter2") || strings.Contains(errMsg, "tok_secret_123") {
		t.Fatalf("expected step error redacted, got %q", errMsg)
	}
	if !strings.Contains(errMsg, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in %q", errMsg)
	}
}
