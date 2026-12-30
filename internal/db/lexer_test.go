package db

import (
	"reflect"
	"strings"
	"testing"
)

func TestSQLLexerFiveEngineGoldenCorpus(t *testing.T) {
	type goldenCase struct {
		name      string
		dialect   SQLDialect
		sql       string
		wantUncl  bool
		wantKind  []SQLTokenKind
		wantStmts []string
	}

	cases := []goldenCase{
		{
			name:    "sqlite_quotes_brackets_comments",
			dialect: DialectSQLite,
			sql:     "/* block */ SELECT [my]]col], `bk``id`, 'it''s; ok', \"tbl\" FROM [users] -- tail\nWHERE id = 1;",
			wantKind: []SQLTokenKind{
				SQLTokComment, SQLTokWord, SQLTokIdentQuoted, SQLTokSymbol,
				SQLTokIdentQuoted, SQLTokSymbol, SQLTokString, SQLTokSymbol,
				SQLTokIdentQuoted, SQLTokWord, SQLTokIdentQuoted, SQLTokComment,
				SQLTokWord, SQLTokWord, SQLTokSymbol, SQLTokWord, SQLTokSemicolon,
			},
		},
		{
			name:    "sqlite_standard_conforming_trailing_backslash",
			dialect: DialectSQLite,
			sql:     `SELECT 'path\'; SELECT 2;`,
			wantStmts: []string{
				`SELECT 'path\'`,
				`SELECT 2`,
			},
		},
		{
			name:    "mysql_backslash_escape_hash_and_exec_comment",
			dialect: DialectMySQL,
			sql:     `SELECT 'it\'s; ok' # hash; comment` + "\n" + `/*!50000 DROP TABLE users */;`,
			wantKind: []SQLTokenKind{
				SQLTokWord, SQLTokString, SQLTokComment,
				SQLTokExecCommentOpen, SQLTokWord, SQLTokWord, SQLTokWord, SQLTokExecCommentClose,
				SQLTokSemicolon,
			},
		},
		{
			name:    "mariadb_backticks_and_exec_comment",
			dialect: DialectMariaDB,
			sql:     "SELECT `a``b` FROM `tbl` /*!40101 WHERE 1=1 */;",
			wantKind: []SQLTokenKind{
				SQLTokWord, SQLTokIdentQuoted, SQLTokWord, SQLTokIdentQuoted,
				SQLTokExecCommentOpen, SQLTokWord, SQLTokWord, SQLTokSymbol, SQLTokWord, SQLTokExecCommentClose,
				SQLTokSemicolon,
			},
		},
		{
			name:    "postgres_dollar_quote_and_standard_strings",
			dialect: DialectPostgres,
			sql:     `SELECT 'abc\'; CREATE FUNCTION f() RETURNS void AS $fn$ BEGIN PERFORM 1; PERFORM 'x'; END; $fn$ LANGUAGE plpgsql;`,
			wantStmts: []string{
				`SELECT 'abc\'`,
				`CREATE FUNCTION f() RETURNS void AS $fn$ BEGIN PERFORM 1; PERFORM 'x'; END; $fn$ LANGUAGE plpgsql`,
			},
		},
		{
			name:    "postgres_empty_dollar_quote_and_escape_string",
			dialect: DialectPostgres,
			sql:     `SELECT $$a;b$$, E'it\'s;ok'::text;`,
			wantKind: []SQLTokenKind{
				SQLTokWord, SQLTokDollarString, SQLTokSymbol, SQLTokString,
				SQLTokSymbol, SQLTokSymbol, SQLTokWord, SQLTokSemicolon,
			},
		},
		{
			name:    "postgres_hash_is_operator_not_comment",
			dialect: DialectPostgres,
			sql:     `SELECT '{"a":1}'::jsonb #> '{a}'; SELECT 2;`,
			wantStmts: []string{
				`SELECT '{"a":1}'::jsonb #> '{a}'`,
				`SELECT 2`,
			},
		},
		{
			name:    "mssql_bracket_idents_and_quotes",
			dialect: DialectMSSQL,
			sql:     `SELECT [user]]name], 'it''s; ok' FROM [dbo].[users];`,
			wantStmts: []string{
				`SELECT [user]]name], 'it''s; ok' FROM [dbo].[users]`,
			},
			wantKind: []SQLTokenKind{
				SQLTokWord, SQLTokIdentQuoted, SQLTokSymbol, SQLTokString,
				SQLTokWord, SQLTokIdentQuoted, SQLTokSymbol, SQLTokIdentQuoted, SQLTokSemicolon,
			},
		},
		{
			name:     "unclosed_dollar_quote_detected",
			dialect:  DialectPostgres,
			sql:      `SELECT $tag$ never closed`,
			wantUncl: true,
		},
		{
			name:     "unclosed_bracket_detected",
			dialect:  DialectMSSQL,
			sql:      `SELECT [users`,
			wantUncl: true,
		},
		{
			name:     "unclosed_exec_comment_detected",
			dialect:  DialectMySQL,
			sql:      `/*!50000 SELECT 1`,
			wantUncl: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mode := sqlScanModeForDialect(tc.dialect)
			toks, unclosed, _ := LexSQL(tc.sql, mode)
			if unclosed != tc.wantUncl {
				t.Fatalf("unclosed=%v want %v (tokens=%+v)", unclosed, tc.wantUncl, toks)
			}
			if tc.wantKind != nil {
				got := make([]SQLTokenKind, len(toks))
				for i, tk := range toks {
					got[i] = tk.Kind
				}
				if !reflect.DeepEqual(got, tc.wantKind) {
					t.Fatalf("kinds mismatch:\ngot:  %v\nwant: %v\ntoks: %+v", got, tc.wantKind, toks)
				}
			}
			if tc.wantStmts != nil {
				stmts := SplitSQLStatementsForDialect(tc.sql, string(tc.dialect))
				if !reflect.DeepEqual(stmts, tc.wantStmts) {
					t.Fatalf("stmts mismatch:\ngot:  %#v\nwant: %#v", stmts, tc.wantStmts)
				}
			}
		})
	}
}

func TestSQLLexerByteOffsetsRoundTrip(t *testing.T) {
	sql := "SELECT [a], 'x''y', E'z\\'', $$hello;$$, /* c */ 1 -- end\n"
	for _, d := range []SQLDialect{DialectSQLite, DialectMySQL, DialectMariaDB, DialectPostgres, DialectMSSQL} {
		toks, _, _ := LexSQL(sql, sqlScanModeForDialect(d))
		for _, tok := range toks {
			if tok.Start < 0 || tok.End > len(sql) || tok.Start >= tok.End {
				t.Fatalf("dialect=%s invalid span [%d:%d] for %q", d, tok.Start, tok.End, tok.Raw)
			}
			if sql[tok.Start:tok.End] != tok.Raw {
				t.Fatalf("dialect=%s span mismatch: %q != %q", d, sql[tok.Start:tok.End], tok.Raw)
			}
		}
	}
}

func TestBindNamedParamsUsesSharedLexer(t *testing.T) {
	sql := `SELECT :name, ':ignored', E':esc\' :still', $$:dollar$$, [col:name], col::text, 1 # :hash` + "\n" + `WHERE id = :id`
	got, err := BindNamedParams(sql, map[string]string{"name": "o'brien", "id": "42"})
	if err != nil {
		t.Fatalf("BindNamedParams: %v", err)
	}
	if !strings.Contains(got, `'o''brien'`) || !strings.Contains(got, `':ignored'`) ||
		!strings.Contains(got, `$$:dollar$$`) || !strings.Contains(got, `[col:name]`) ||
		!strings.Contains(got, `col::text`) || !strings.Contains(got, `WHERE id = '42'`) {
		t.Fatalf("unexpected bound SQL: %s", got)
	}
}

func TestSQLLexerNestedCommentsDialectGated(t *testing.T) {
	payload := "SELECT 1 /* /* */ ; DROP TABLE users -- */"

	for _, d := range []SQLDialect{DialectSQLite, DialectMySQL, DialectMariaDB} {
		toks, unclosed, flags := LexSQL(payload, sqlScanModeForDialect(d))
		if unclosed {
			t.Fatalf("dialect=%s: expected comment closed on first */, got unclosed", d)
		}
		if !flags.sawNestedBlockComment {
			t.Fatalf("dialect=%s: expected sawNestedBlockComment=true", d)
		}
		sawSemi, sawDrop := false, false
		for _, tok := range toks {
			if tok.Kind == SQLTokSemicolon {
				sawSemi = true
			}
			if tok.Kind == SQLTokWord && tok.Upper == "DROP" {
				sawDrop = true
			}
		}
		if !sawSemi || !sawDrop {
			t.Fatalf("dialect=%s: expected semicolon and DROP after first */, got %+v", d, toks)
		}
		// /*/*/ must close cleanly on non-nesting dialects.
		if _, uncl, _ := LexSQL("SELECT /*/*/ 1", sqlScanModeForDialect(d)); uncl {
			t.Fatalf("dialect=%s: expected /*/*/ to close cleanly", d)
		}
	}

	for _, d := range []SQLDialect{DialectPostgres, DialectMSSQL} {
		toks, unclosed, flags := LexSQL(payload, sqlScanModeForDialect(d))
		if unclosed {
			t.Fatalf("dialect=%s: expected nested comment closed cleanly", d)
		}
		if !flags.sawNestedBlockComment {
			t.Fatalf("dialect=%s: expected sawNestedBlockComment=true", d)
		}
		for _, tok := range toks {
			if tok.Kind == SQLTokSemicolon || (tok.Kind == SQLTokWord && tok.Upper == "DROP") {
				t.Fatalf("dialect=%s: expected nested comment to hide %+v", d, tok)
			}
		}
		if _, uncl, _ := LexSQL("SELECT 1 /* /* */", sqlScanModeForDialect(d)); !uncl {
			t.Fatalf("dialect=%s: expected /* /* */ to be reported unclosed", d)
		}
	}
}
