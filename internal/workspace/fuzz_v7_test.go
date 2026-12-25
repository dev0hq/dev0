package workspace

import "testing"

func FuzzRepoSQLFrontmatter(f *testing.F) {
	f.Add("active_users.sql", "-- @dev0 name: Active Users\n-- @dev0 connection: local-pg\n-- @dev0 database: app\n-- @dev0 folder: reporting\n-- @dev0 description: List active users\n\nSELECT * FROM users WHERE active = true;\n")
	f.Add("inline.sql", "-- @dev0 name: Inline Query connection: app-mysql database: billing\nSELECT 1;")
	f.Add("empty.sql", "")
	f.Add("../evil.sql", "-- @dev0 name: \x00\r\nDROP TABLE x;")
	f.Add("weird.sql", "\n\n-- @dev0\n-- not frontmatter\nSELECT 'a';")

	f.Fuzz(func(t *testing.T, fileName, raw string) {
		q := ParseWorkspaceSQLQuery(fileName, raw)
		formatted := FormatWorkspaceSQLQuery(q)
		_ = ParseWorkspaceSQLQuery(fileName, formatted)
		_ = slugifyQueryFileName(q.Name)
		_, _ = validateQueryFileName(fileName)
	})
}
