package db

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestBuildFKLookupQueryDialectsAndSafety(t *testing.T) {
	cases := []struct {
		engine    string
		req       FKLookupRequest
		wantSub   []string
		wantArgs  int
		wantLimit int
	}{
		{
			engine:    "sqlite",
			req:       FKLookupRequest{RefTable: "users", RefColumn: "id", LabelCol: "email", Search: "50%_!a", Limit: 200},
			wantSub:   []string{`SELECT "id", "email" FROM "users"`, `ESCAPE '!'`, `LIMIT ?`},
			wantArgs:  3,
			wantLimit: 50,
		},
		{
			engine:    "mysql",
			req:       FKLookupRequest{RefTable: "users", RefColumn: "id", LabelCol: "name", Search: "alice", Limit: 10},
			wantSub:   []string{"SELECT `id`, `name` FROM `users`", "CAST(`id` AS CHAR)", "LIMIT ?"},
			wantArgs:  3,
			wantLimit: 10,
		},
		{
			engine:    "mariadb",
			req:       FKLookupRequest{RefTable: "orders", RefColumn: "id", Search: "42", Limit: 0},
			wantSub:   []string{"SELECT `id` FROM `orders`", "LOWER(CAST(`id` AS CHAR)) LIKE LOWER(?)", "LIMIT ?"},
			wantArgs:  2,
			wantLimit: 25,
		},
		{
			engine:    "postgres",
			req:       FKLookupRequest{RefTable: "app.users", RefColumn: "id", LabelCol: "email", Search: "bob", Limit: 99},
			wantSub:   []string{`SELECT "id", "email" FROM "app"."users"`, `ILIKE $1 ESCAPE '!'`, `LIMIT $2`},
			wantArgs:  2,
			wantLimit: 50,
		},
		{
			engine:    "mssql",
			req:       FKLookupRequest{RefTable: "dbo.Users", RefColumn: "ID", LabelCol: "FullName", Search: "carol", Limit: 60},
			wantSub:   []string{`SELECT TOP (@p1) [ID], [FullName] FROM [dbo].[Users]`, `CAST([ID] AS NVARCHAR(4000))`, `LIKE LOWER(@p2)`},
			wantArgs:  3,
			wantLimit: 50,
		},
	}

	for _, tc := range cases {
		t.Run(tc.engine, func(t *testing.T) {
			sqlText, args, lim, err := buildFKLookupQuery(tc.engine, tc.req)
			if err != nil {
				t.Fatalf("buildFKLookupQuery(%s): %v", tc.engine, err)
			}
			if lim != tc.wantLimit {
				t.Fatalf("expected limit %d, got %d", tc.wantLimit, lim)
			}
			if len(args) != tc.wantArgs {
				t.Fatalf("expected %d args, got %d (%v)", tc.wantArgs, len(args), args)
			}
			for _, sub := range tc.wantSub {
				if !strings.Contains(sqlText, sub) {
					t.Fatalf("query %q missing %q", sqlText, sub)
				}
			}
		})
	}

	// Verify LIKE metacharacter escaping.
	if got := escapeLikeBang("100%_!done"); got != "100!%!_!!done" {
		t.Fatalf("unexpected escaped pattern: %q", got)
	}

	// Reject SQL injection in identifiers.
	for _, bad := range []FKLookupRequest{
		{RefTable: "users; DROP TABLE x", RefColumn: "id"},
		{RefTable: "users", RefColumn: "id FROM secrets --"},
		{RefTable: "users", RefColumn: "id", LabelCol: "name, password"},
	} {
		if _, _, _, err := buildFKLookupQuery("postgres", bad); err == nil {
			t.Fatalf("expected unsafe identifier error for %+v", bad)
		}
	}
}

func TestLookupFKValuesSQLiteIntegrationAndCap(t *testing.T) {
	dir := t.TempDir()
	conn := store.DBConnection{ID: "fk-sqlite", Label: "FK", Engine: "sqlite", FilePath: filepath.Join(dir, "fk.sqlite")}
	mgr := NewManager(nil)
	t.Cleanup(mgr.ClosePools)

	if _, err := mgr.RunQuery("", conn, "", `CREATE TABLE orgs (id INTEGER PRIMARY KEY, name TEXT);`, false, 10, 0); err != nil {
		t.Fatalf("create orgs: %v", err)
	}
	var sb strings.Builder
	sb.WriteString("INSERT INTO orgs (id, name) VALUES ")
	for i := 1; i <= 65; i++ {
		if i > 1 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, "(%d, 'Org %02d')", i, i)
	}
	sb.WriteByte(';')
	if _, err := mgr.RunQuery("", conn, "", sb.String(), false, 10, 0); err != nil {
		t.Fatalf("seed orgs: %v", err)
	}

	// Request > 50 rows must cap at 50 and set Truncated=true.
	res, err := mgr.LookupFKValues(context.Background(), conn, "", FKLookupRequest{
		RefTable:  "orgs",
		RefColumn: "id",
		Limit:     100,
	})
	if err != nil {
		t.Fatalf("LookupFKValues cap: %v", err)
	}
	if len(res.Options) != 50 || !res.Truncated {
		t.Fatalf("expected 50 truncated options, got len=%d truncated=%v", len(res.Options), res.Truncated)
	}
	if res.LabelCol != "name" || res.Options[0].Label != "Org 01" {
		t.Fatalf("expected auto-selected labelCol 'name', got %+v (first=%+v)", res.LabelCol, res.Options[0])
	}

	// Search filters parameterized values safely (including SQL metachars).
	filtered, err := mgr.LookupFKValues(context.Background(), conn, "", FKLookupRequest{
		RefTable:  "orgs",
		RefColumn: "id",
		Search:    "Org 0",
		Limit:     20,
	})
	if err != nil {
		t.Fatalf("LookupFKValues filtered: %v", err)
	}
	if len(filtered.Options) != 9 || filtered.Truncated {
		t.Fatalf("expected 9 matching options, got len=%d truncated=%v", len(filtered.Options), filtered.Truncated)
	}

	inj, err := mgr.LookupFKValues(context.Background(), conn, "", FKLookupRequest{
		RefTable:  "orgs",
		RefColumn: "id",
		Search:    "' OR '1'='1",
		Limit:     20,
	})
	if err != nil {
		t.Fatalf("LookupFKValues injection search: %v", err)
	}
	if len(inj.Options) != 0 {
		t.Fatalf("expected 0 options for SQL injection string, got %d", len(inj.Options))
	}
}
