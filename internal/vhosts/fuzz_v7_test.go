package vhosts

import (
	"strings"
	"testing"
)

func FuzzEnvRewrite(f *testing.F) {
	f.Add("APP_NAME=dev0\nAPP_URL=http://app.test\nDB_DATABASE=app\n", "https://feat.app.test", "app_wt_feat", "feat:")
	f.Add("# comment\r\nexport APP_URL=http://old.test\r\nDB_DATABASE=old\r\n", "http://new.test", "new db", "pfx #1")
	f.Add("", "http://a.test", "db_1", "")
	f.Add("APP_URL=x\n", "http://bad\nINJECT=1", "db", "")
	f.Add("  APP_URL = old\nNO_EQUALS\nexport DB_DATABASE=x", "http://ok.test", "ok_db", "ok:")

	f.Fuzz(func(t *testing.T, content, appURL, dbName, redisPrefix string) {
		opts := EnvRewriteOptions{
			AppURL:      appURL,
			DBDatabase:  dbName,
			RedisPrefix: redisPrefix,
		}
		out, err := ApplyEnvRewrite(content, opts)
		if err != nil {
			// Validation must reject control chars consistently.
			if opts.Validate() == nil {
				t.Fatalf("ApplyEnvRewrite failed despite Validate()==nil: %v", err)
			}
			return
		}
		// Valid rewrites must never inject a newline into a single-key value.
		if strings.ContainsAny(appURL, "\r\n") || strings.ContainsAny(dbName, "\r\n") || strings.ContainsAny(redisPrefix, "\r\n") {
			t.Fatalf("ApplyEnvRewrite accepted control newline in options: %+v", opts)
		}
		_ = out
	})
}
