package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const maxHTTPRealtimeTemplatePayloadBytes = 256 << 10 // 256 KiB

// HTTPRealtimeTemplate persists a reusable WebSocket or SSE message template in SQLite.
type HTTPRealtimeTemplate struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Protocol  string `json:"protocol"` // ws | sse
	URL       string `json:"url"`
	Payload   string `json:"payload"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// MigrateHTTPRealtimeTemplates idempotently creates the http_realtime_templates table.
func (d *DB) MigrateHTTPRealtimeTemplates() error {
	if d == nil || d.sql == nil {
		return fmt.Errorf("database unavailable")
	}
	return d.httpRealtimeInit.run(func() error {
		return d.ApplyModuleMigrations("http_realtime", []Migration{
			{
				Version: 1,
				DDL: `CREATE TABLE IF NOT EXISTS http_realtime_templates (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				protocol TEXT NOT NULL DEFAULT 'ws',
				url TEXT NOT NULL DEFAULT '',
				payload TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL,
				updated_at TEXT NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_http_realtime_templates_proto ON http_realtime_templates(protocol, name);`,
			},
		})
	})
}

func normalizeRealtimeProtocol(proto string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "", "ws", "wss", "websocket":
		return "ws", nil
	case "sse", "eventsource":
		return "sse", nil
	default:
		return "", fmt.Errorf("unsupported realtime protocol %q (expected \"ws\" or \"sse\")", proto)
	}
}

// ListHTTPRealtimeTemplates returns saved WS/SSE message templates, optionally filtered by protocol.
func (d *DB) ListHTTPRealtimeTemplates(protocol string) ([]HTTPRealtimeTemplate, error) {
	if err := d.MigrateHTTPRealtimeTemplates(); err != nil {
		return nil, err
	}
	filter := strings.TrimSpace(protocol)
	var (
		q    string
		args []any
	)
	if filter == "" || strings.EqualFold(filter, "all") {
		q = `SELECT id, name, protocol, url, payload, created_at, updated_at FROM http_realtime_templates ORDER BY name ASC, id ASC`
	} else {
		norm, err := normalizeRealtimeProtocol(filter)
		if err != nil {
			return nil, err
		}
		q = `SELECT id, name, protocol, url, payload, created_at, updated_at FROM http_realtime_templates WHERE protocol = ? ORDER BY name ASC, id ASC`
		args = []any{norm}
	}
	rows, err := d.sql.QueryContext(context.Background(), q, args...)
	if err != nil {
		return nil, fmt.Errorf("list http realtime templates: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]HTTPRealtimeTemplate, 0)
	for rows.Next() {
		var tpl HTTPRealtimeTemplate
		if err := rows.Scan(&tpl.ID, &tpl.Name, &tpl.Protocol, &tpl.URL, &tpl.Payload, &tpl.CreatedAt, &tpl.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan http realtime template: %w", err)
		}
		out = append(out, tpl)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// SaveHTTPRealtimeTemplate validates, redacts secrets, and upserts a WS/SSE message template.
func (d *DB) SaveHTTPRealtimeTemplate(tpl HTTPRealtimeTemplate) (HTTPRealtimeTemplate, error) {
	if err := d.MigrateHTTPRealtimeTemplates(); err != nil {
		return HTTPRealtimeTemplate{}, err
	}
	tpl.Name = strings.TrimSpace(tpl.Name)
	if tpl.Name == "" {
		return HTTPRealtimeTemplate{}, fmt.Errorf("template name is required")
	}
	proto, err := normalizeRealtimeProtocol(tpl.Protocol)
	if err != nil {
		return HTTPRealtimeTemplate{}, err
	}
	tpl.Protocol = proto
	if len(tpl.Payload) > maxHTTPRealtimeTemplatePayloadBytes {
		return HTTPRealtimeTemplate{}, fmt.Errorf("template payload exceeds %d KiB limit", maxHTTPRealtimeTemplatePayloadBytes>>10)
	}
	tpl.URL = Redact(strings.TrimSpace(tpl.URL))
	tpl.Payload = Redact(tpl.Payload)

	tpl.ID = strings.TrimSpace(tpl.ID)
	if tpl.ID == "" {
		id, err := NewSecretRef("hrt")
		if err != nil {
			return HTTPRealtimeTemplate{}, err
		}
		tpl.ID = id
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(tpl.CreatedAt) == "" {
		tpl.CreatedAt = now
	}
	tpl.UpdatedAt = now

	if _, err := d.sql.ExecContext(context.Background(),
		`INSERT INTO http_realtime_templates (id, name, protocol, url, payload, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			protocol = excluded.protocol,
			url = excluded.url,
			payload = excluded.payload,
			updated_at = excluded.updated_at`,
		tpl.ID, tpl.Name, tpl.Protocol, tpl.URL, tpl.Payload, tpl.CreatedAt, tpl.UpdatedAt,
	); err != nil {
		return HTTPRealtimeTemplate{}, fmt.Errorf("save http realtime template: %w", err)
	}
	return tpl, nil
}

// DeleteHTTPRealtimeTemplate removes a saved WS/SSE message template by ID.
func (d *DB) DeleteHTTPRealtimeTemplate(id string) error {
	if err := d.MigrateHTTPRealtimeTemplates(); err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return fmt.Errorf("template id is required")
	}
	if _, err := d.sql.ExecContext(context.Background(), `DELETE FROM http_realtime_templates WHERE id = ?`, cleanID); err != nil {
		return fmt.Errorf("delete http realtime template: %w", err)
	}
	return nil
}
