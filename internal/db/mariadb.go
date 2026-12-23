package db

import "strings"

func init() {
	_ = drivers.Register("mariadb", openMySQL)
}

// isMySQLFamily reports whether engine uses the MySQL wire protocol and SQL dialect.
func isMySQLFamily(engine string) bool {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "mysql", "mariadb":
		return true
	default:
		return false
	}
}

// isMSSQL reports whether engine is Microsoft SQL Server (T-SQL dialect).
func isMSSQL(engine string) bool {
	return strings.EqualFold(strings.TrimSpace(engine), "mssql")
}
