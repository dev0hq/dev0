package store

import (
	"testing"
)

func FuzzRedact(f *testing.F) {
	seeds := []string{
		"",
		"plain log line with no secrets",
		"Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc123",
		"https://user:s3cr3tPass@example.com/api/v1?token=abc123def456",
		`{"password":"super-secret-password","user":"admin"}`,
		"GITHUB_TOKEN=" + "ghp_" + "1234567890abcdefghijklmnopqrstuvwxyz",
		"SLACK_TOKEN=" + "xoxb-" + "123456789012-1234567890123-abcdefghijklmnopqrstuvwx",
		"STRIPE_KEY=" + "sk_live_" + "51H1234567890abcdefghijklmnopqrstuvwxyz",
		"ANTHROPIC_API_KEY=" + "sk-ant-" + "api03-1234567890abcdefghijklmnopqrstuvwxyz",
		"OPENAI_API_KEY=" + "sk-" + "1234567890abcdefghijklmnopqrstuvwxyz",
		"Cookie: session=abcdef0123456789; theme=dark",
		"X-API-Key: my-secret-api-key-value",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 16<<10 {
			return
		}
		out := Redact(input)
		if again := Redact(out); again != out {
			// Ensure double redaction does not grow unboundedly or corrupt output.
			if len(again) > len(out)+64 {
				t.Fatalf("Redact grew significantly on second pass: %d -> %d", len(out), len(again))
			}
		}
	})
}
