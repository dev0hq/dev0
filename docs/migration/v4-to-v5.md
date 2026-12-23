# Upgrading from v4.x to v5.0.0

`dev0 v5.0.0` overhauls the **Databases** module into a HeidiSQL-style multi-database workbench with server-level connections, an 8-tab right workspace, inline Table Designer, Power Data Grid, Server Admin console, streaming SQL dump dialog, expanded `db` CLI verbs, and three read-only MCP tools.

::: tip Zero-loss data upgrade
`config.json` (`schemaVersion: 4`), `.dev0.json` (`schemaVersion: 4`), `dev0.db`, and OS keyring / Windows Credential Manager secrets require **no breaking schema migration**. Every existing v4 connection opens directly in v5.0.
:::

## What Changed

| Surface | v4.x | v5.0.0 | Impact |
| --- | --- | --- | --- |
| **Connection `databaseName`** | Usually specified per DB | Optional for MySQL & PostgreSQL (`WithDatabase` overrides per call; connection pool keyed by `(connID, database)`) | Existing connections with `databaseName` continue to auto-select that DB; blank `databaseName` enables server-level browsing |
| **Sidebar layout** | Connections + nested table list | Left sidebar shows **Connections & expandable Databases tree only**; tables/views/triggers/routines/events live in the right **Database** tab | Cleaner navigation on multi-DB servers; pin favorites & toggle system DBs |
| **Right workspace** | Split editor/grid + bottom pane | **8 tabs:** `Database \| Table \| Data \| Query \| ER \| Diff \| Backups \| Server` + collapsible **`SQL Log`** strip | Inline Create/Alter Table Designer, Server Admin, and SQL Activity Log without modal clutter |
| **CLI (`--cli db`)** | Listed connections only | Adds `db list`, `db databases <connId>`, `db objects <connId> [database]`, `db schema <connId> <table> [database]`, `db processes <connId>` | Fully backward compatible (`db` with no subcommand still defaults to `list`) |
| **MCP Bridge** | Existing v4 tools | Adds 3 read-only tools: `db_list_databases`, `db_list_objects` (500 cap), `db_table_schema` (200 trigger cap) | Zero change to existing MCP permissions or write approval rules |

## Retired Internal UI Components

If you maintain local forks or custom UI patches referencing internal Database view files, note these components were replaced in `v5.0.0`:

| Removed file | Replaced by |
| --- | --- |
| `frontend/src/views/database/DbTablesSidebar.svelte` | `DbConnectionDbTree.svelte` + `DbObjectsPane.svelte` / `DbObjectsToolbar.svelte` |
| `frontend/src/views/database/DbBottomPane.svelte` | `DbWorkspaceTabs.svelte` + `DbWorkspaceHost.svelte` + `DbSqlActivityLog.svelte` |
| `frontend/src/views/database/DbSchemaTable.svelte` | `DbTableDesignerPane.svelte` + `DbDesigner{Columns,Indexes,Fks,Options}Tab.svelte` |

Additional new workbench panes: `DbDataPane.svelte`, `DbQueryWorkspace.svelte`, `DbServerPane.svelte`, `DbCreateDatabaseDialog.svelte`, and `DbTransferDialog.svelte`.

## New Backend RPCs & Modules

- **`internal/db/`:** `databases.go`, `objects.go`, `ddl_designer.go`, `export_rows.go`, `server_info.go`, `dump_advanced.go`
- **`internal/app/`:** `mod_db_objects.go` (catalog/object/DDL/maintenance/row-format/database-scoped query & edit RPCs), `mod_db_admin.go` (server summary/processes/variables/status/users & `ExportDBSQLAdvanced`), `mcp_db_v5.go` (read-only MCP v5 tool handlers)

## Upgrade Checklist

1. Close `dev0` cleanly (**Quit & stop stack** in the tray if you want `dev0d` restarted on the new binary).
2. Update via Scoop (`scoop update dev0`), the Windows installer, or the release archive.
3. Launch `dev0` and verify your connections in **Databases**. Expand a MySQL/PostgreSQL connection to browse databases or click **Database** to inspect tables, views, triggers, routines, and events.
4. *(Optional)* Run `dev0.exe --cli db databases <connId>` to verify CLI discovery headlessly.

## Rollback to `v4.0.2`

Because `v5.0.0` introduces no breaking `config.json` or SQLite table migration:

1. Quit `dev0` completely (**Quit & stop stack**).
2. Reinstall `v4.0.2` from [GitHub Releases](https://github.com/dev0hq/dev0/releases/tag/v4.0.2) (or `scoop reset dev0@4.0.2` if pinned locally).
3. Relaunch `dev0.exe` — your `%AppData%\dev0\config.json` (`schemaVersion: 4`), `%AppData%\dev0\dev0.db`, and OS keyring credentials remain intact and load immediately.
4. *(Optional)* If you created a server-level connection in v5.0 with a blank `databaseName`, fill in a default `databaseName` when editing that connection in `v4.0.2`.

See [Database Workbench](../guide/database.md) for the full feature walkthrough.
