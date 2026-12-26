package db

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

// ForeignKeyEdge links a table.column to a referenced table.column for ER diagrams.
type ForeignKeyEdge struct {
	FromTable  string `json:"fromTable"`
	FromColumn string `json:"fromColumn"`
	ToTable    string `json:"toTable"`
	ToColumn   string `json:"toColumn"`
}

// ERTable describes one table node inside an ER diagram.
type ERTable struct {
	Name    string       `json:"name"`
	Columns []ColumnInfo `json:"columns"`
}

// ERDiagram holds tables, relationships, and Mermaid ER syntax.
type ERDiagram struct {
	Tables  []ERTable        `json:"tables"`
	Edges   []ForeignKeyEdge `json:"edges"`
	Mermaid string           `json:"mermaid"`
}

var mermaidSafeRe = regexp.MustCompile(`[^a-zA-Z0-9_]`)

func sanitizeMermaidIdent(raw string) string {
	s := mermaidSafeRe.ReplaceAllString(raw, "_")
	s = strings.Trim(s, "_")
	if s == "" {
		return "entity"
	}
	if s[0] >= '0' && s[0] <= '9' {
		s = "e_" + s
	}
	return s
}

func sanitizeMermaidLabel(raw string) string {
	s := strings.NewReplacer("\r", " ", "\n", " ", `"`, "'", "%", "_", "{", "(", "}", ")").Replace(raw)
	return strings.TrimSpace(s)
}

// BuildERDiagram introspects tables, columns, and foreign keys and emits Mermaid ER syntax.
func (m *Manager) BuildERDiagram(conn store.DBConnection, password string) (ERDiagram, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return ERDiagram{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	schema, err := loadSchemaMapWithHandle(ctx, handle, conn.Engine)
	if err != nil {
		return ERDiagram{}, err
	}
	names := make([]string, 0, len(schema))
	for k := range schema {
		names = append(names, k)
	}
	sort.Strings(names)

	tables := make([]ERTable, 0, len(names))
	for _, n := range names {
		tables = append(tables, ERTable{Name: n, Columns: schema[n]})
	}
	edges, _ := listForeignKeysWithHandle(ctx, handle, conn.Engine, names)

	var sb strings.Builder
	sb.WriteString("erDiagram\n")
	for _, t := range tables {
		fmt.Fprintf(&sb, "    %s {\n", sanitizeMermaidIdent(t.Name))
		for _, c := range t.Columns {
			typ := sanitizeMermaidIdent(c.Type)
			if typ == "" || typ == "entity" {
				if strings.TrimSpace(c.Type) == "" {
					typ = "TEXT"
				}
			}
			pk := ""
			if c.PrimaryKey {
				pk = " PK"
			}
			fmt.Fprintf(&sb, "        %s %s%s\n", typ, sanitizeMermaidIdent(c.Name), pk)
		}
		sb.WriteString("    }\n")
	}
	for _, e := range edges {
		fmt.Fprintf(&sb, "    %s ||--o{ %s : \"%s\"\n", sanitizeMermaidIdent(e.ToTable), sanitizeMermaidIdent(e.FromTable), sanitizeMermaidLabel(e.FromColumn))
	}

	return ERDiagram{Tables: tables, Edges: edges, Mermaid: sb.String()}, nil
}

func listForeignKeysWithHandle(ctx context.Context, handle *sql.DB, engine string, tables []string) ([]ForeignKeyEdge, error) {
	var edges []ForeignKeyEdge
	switch strings.ToLower(engine) {
	case "sqlite":
		rows, err := handle.QueryContext(ctx, `
			SELECT m.name, f."table", f."from", f."to"
			FROM sqlite_master m
			JOIN pragma_foreign_key_list(m.name) f
			WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'
			ORDER BY m.name, f."id", f."seq"`)
		if err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var e ForeignKeyEdge
				if err := rows.Scan(&e.FromTable, &e.ToTable, &e.FromColumn, &e.ToColumn); err == nil {
					edges = append(edges, e)
				}
			}
			if rows.Err() != nil {
				edges = nil
			}
		}
	case "mysql", "mariadb":
		rows, err := handle.QueryContext(ctx, `
			SELECT table_name, column_name, referenced_table_name, referenced_column_name
			FROM information_schema.KEY_COLUMN_USAGE
			WHERE table_schema = DATABASE() AND referenced_table_name IS NOT NULL`)
		if err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var e ForeignKeyEdge
				if err := rows.Scan(&e.FromTable, &e.FromColumn, &e.ToTable, &e.ToColumn); err == nil {
					edges = append(edges, e)
				}
			}
			if rows.Err() != nil {
				edges = nil
			}
		}
	case "postgres":
		q := fmt.Sprintf(`
			SELECT tc.table_schema, tc.table_name, kcu.column_name, ccu.table_schema, ccu.table_name, ccu.column_name
			FROM information_schema.table_constraints tc
			JOIN information_schema.key_column_usage kcu
			  ON tc.constraint_name = kcu.constraint_name
			 AND tc.table_schema = kcu.table_schema
			 AND tc.table_name = kcu.table_name
			JOIN information_schema.constraint_column_usage ccu
			  ON ccu.constraint_name = tc.constraint_name
			 AND tc.constraint_schema = ccu.constraint_schema
			WHERE tc.constraint_type = 'FOREIGN KEY'
			  AND tc.table_schema %s`, fmt.Sprintf(pgUserSchemaFilter, "tc.table_schema", "tc.table_schema"))
		rows, err := handle.QueryContext(ctx, q)
		if err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var fromSchema, fromTbl, toSchema, toTbl string
				var e ForeignKeyEdge
				if err := rows.Scan(&fromSchema, &fromTbl, &e.FromColumn, &toSchema, &toTbl, &e.ToColumn); err == nil {
					e.FromTable = formatPGQualifiedTable(fromSchema, fromTbl)
					e.ToTable = formatPGQualifiedTable(toSchema, toTbl)
					edges = append(edges, e)
				}
			}
			if rows.Err() != nil {
				edges = nil
			}
		}
	case "mssql":
		rows, err := handle.QueryContext(ctx, `
			SELECT ps.name, pt.name, pc.name, rs.name, rt.name, rc.name
			FROM sys.foreign_key_columns fkc
			JOIN sys.tables pt ON pt.object_id = fkc.parent_object_id
			JOIN sys.schemas ps ON ps.schema_id = pt.schema_id
			JOIN sys.columns pc ON pc.object_id = fkc.parent_object_id AND pc.column_id = fkc.parent_column_id
			JOIN sys.tables rt ON rt.object_id = fkc.referenced_object_id
			JOIN sys.schemas rs ON rs.schema_id = rt.schema_id
			JOIN sys.columns rc ON rc.object_id = fkc.referenced_object_id AND rc.column_id = fkc.referenced_column_id
			ORDER BY ps.name, pt.name, fkc.constraint_column_id`)
		if err == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var fs, ft, ts, tt string
				var e ForeignKeyEdge
				if err := rows.Scan(&fs, &ft, &e.FromColumn, &ts, &tt, &e.ToColumn); err == nil {
					e.FromTable = formatMSSQLQualifiedTable(fs, ft)
					e.ToTable = formatMSSQLQualifiedTable(ts, tt)
					edges = append(edges, e)
				}
			}
			if rows.Err() != nil {
				edges = nil
			}
		}
	}
	return edges, nil
}
