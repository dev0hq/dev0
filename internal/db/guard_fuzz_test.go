package db

import "testing"

func FuzzValidateQuery(f *testing.F) {
	f.Add("SELECT * FROM users")
	f.Add("EXPLAIN ANALYZE SELECT 1")
	f.Add("DROP TABLE users")
	f.Add("PRAGMA journal_mode = WAL")
	f.Add("/* comment */ DELETE FROM users WHERE id = 1")
	f.Fuzz(func(_ *testing.T, query string) {
		_ = ValidateQuery(query, true, true)
		_ = ValidateQuery(query, true, false)
	})
}
