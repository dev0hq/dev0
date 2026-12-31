# Database Workbench

Starting in **`v5.0.0`** (and expanded through **`v11.0.0`**), the **Databases** module uses a HeidiSQL-style workbench split designed for fast multi-database browsing, inline schema design, FK lookup autocomplete, visual multi-engine `EXPLAIN`, bulk data inspection, row-level data diff/sync, scheduled encrypted backups, workspace-shared repo SQL, and server administration across **MySQL / MariaDB**, **PostgreSQL**, **Microsoft SQL Server (MSSQL)**, and **SQLite** (including SSH-tunneled connections).

## Workbench Layout

- **Left sidebar — Connections & Databases tree only:** Lists saved SQL connections (plus active `db:driver` plugins and unified discovered sources), filterable by label/engine/host/database. Expanding a server connection reveals its databases (`tableCount`, `sizeBytes`), with **Pin database** and a toolbar toggle to show/hide system databases (`information_schema`, `mysql`, `performance_schema`, `sys`, `template0`, `template1`). Tables and other objects live strictly in the right workspace so the tree stays compact even on busy servers.
- **Right workspace — 8 tabs:** `Database | Table | Data | Query | ER | Diff | Backups | Server`, with an active `database › table` breadcrumb on the right.
- **Collapsible SQL Activity Log:** Toggle **`SQL Log (N)`** in the tab bar (or click the bottom strip header) to inspect every executed statement with timestamp, status dot, database badge, duration (`ms`), row count, **Copy SQL**, **Open in Query**, and **Clear**.

::: tip Server-level connections
`databaseName` is optional when creating a MySQL or PostgreSQL connection. Leave it blank to connect at the server level, browse every catalog you have access to, and pool connections cleanly per `(connID, database)`.
:::

## Connection Folders, SSH Tunneling & Draft Testing (`v5.1.0`)

- **Nested folder grouping:** Organize saved connections into hierarchical `/`-delimited folders (for example `Clients/Acme` or `Production/Core`) via the **Folder / Group** input in the connection dialog. The sidebar header offers **`Folder | Env | Flat`** grouping toggles with persistent expand/collapse state, auto-expanding matching branches while filtering (including SSH bastion labels).
- **Inline SSH Tunnel tab:** Non-SQLite connections include a **`SSH Tunnel`** tab with `Direct (no SSH) | Saved SSH host | Create & attach` modes. Create a bastion/tunnel host inline (including optional jump host and OS Keyring password/passphrase) without leaving the dialog; secrets are cleared from the form immediately after saving. When a draft or saved SSH test hits an unknown host key, click **Trust host key & retry** to approve the TOFU challenge and re-run the check.
- **Opt-in production write unlock:** Selecting `production` defaults **Read-only** to checked, while allowing explicit unlock when needed. Unlocked production connections display an inline warning banner and still require `confirmProd` confirmation for destructive and batch operations.
- **Pre-save `Test connection`:** Test unsaved or edited connection drafts directly from the dialog footer (`testDBConnectionDraft`) to see inline latency (`Connected in <ms> ms`), server version, `via SSH: <hostLabel>`, and `TLS` status before saving.

## Workspace Tabs

| Tab | What it does |
| --- | --- |
| **Database** | Object explorer (`All`, `Tables`, `Views`, `Triggers`, `Routines`, `Events`), `/` instant filter, PostgreSQL schema picker, sortable columns (Rows, Size, Engine, Collation, Updated), DDL inspection, and multi-select maintenance (`Analyze`, `Optimize`, `Check`, `Truncate`, `Drop`). |
| **Table** | Inline Table Designer (`Columns`, `Indexes`, `Foreign Keys`, `Options`, `SQL`) supporting both **Create** and **Alter** modes with live dialect-aware SQL diff preview before applying. |
| **Data** | Power Data Grid with **Visual** and **Raw WHERE** filters (validated, with persisted history), multi-column sorting, column resize & visibility picker, optional exact `SELECT COUNT(*)`, FK jump back/forward history, staged composite-PK inline edits, bulk delete/duplicate, and **Copy As** (`SQL INSERT`, `SQL UPDATE`, `CSV`, `TSV`, `JSON`, `Markdown`). |
| **Query** | Multi-tab SQL editor (up to 8 tabs) with schema-aware autocomplete, statement-at-cursor execution (`Ctrl+Enter`), formatter (`Shift+Alt+F`), pinned session transactions (`Begin`/`Commit`/`Rollback`), timeout selector, and `EXPLAIN` / rollback-wrapped `EXPLAIN ANALYZE`. |
| **ER** | Interactive SVG entity-relationship diagram for the active database with click-to-open table data and **Mermaid** copy export. |
| **Diff** | **`Schema Diff \| Data Diff`** toggle: compare schemas across connections and export migration SQL, or run row-level **Data Diff & Sync** with auto-detected PKs, row preview, `SyncSQL`, `readOnly` target lock, and `confirmProd` protection (`v6.0.0`). |
| **Backups** | View, restore, delete, prune, and restore **AES-256-GCM encrypted `.sql.gz.enc`** backups (`v6.0.0`; passphrases cleared immediately after each RPC). |
| **Server** | Server Admin console (`Processes`, `Variables`, `Status`, `Users`) with live summary metrics (`Uptime`, `Conns`, `User`, `Host`), optional auto-refresh, case-insensitive filter, and process kill action. |

## Database Pro Additions (`v6.0.0` – `v12.0.0`)

- **CDC over `dev0d` & Zero-Copy `dev0_file_vtab` (`v12.0.0`):** Routes live CDC events (`db.cdc.event`) through `dev0d` when `daemon.ownDataPlane` is enabled (graceful `--in-process` fallback) and raises streaming zero-copy `dev0_file_vtab` CSV/JSONL/Parquet analytics up to `1 GiB` with live scan telemetry badges (`EngineMode`, `ZeroCopy`, `Spilled`, `RowsScanned`, `BytesRead`).
- **AST SQL Policy Engine, Parquet v2 Codecs & SQLite vtab (`v11.0.0`):** Adds an AST-based SQL policy engine, Parquet v2 codecs with disk spill, pure-Go CDC stream enhancements, and SQLite virtual table support.
- **Streaming Parquet/NDJSON Local File SQL Analytics (`v10.0.0`):** Chunked constant-RAM reader with `context` + `sqlite3_interrupt` cancellation, native file picker, and `.parquet`/NDJSON/CSV/JSON export (with bounds-checked Thrift/Parquet decoding, `CGO_ENABLED=0`, strict UNC/traversal/symlink refusal).
- **Pure-Go Local CDC (`v10.0.0`):** Opt-in pure-Go change-data-capture readers (`pglogrepl`, MySQL binlog, SQLite WAL/`data_version`, Redis streams) feeding the lazy **Live Changes** pane (`DbLiveChangesPane.svelte`).
- **Multi-Engine Persisted Plan Drift & `--cli db plan-check` (`v10.0.0`):** SQLite-backed baseline history and regression diffs across SQLite, PostgreSQL, MySQL, and MSSQL with a CI exit-code gate (`dev0 --cli db plan-check`).
- **Live Shared Data Plane (`v10.0.0`, default `daemon.ownDataPlane: true`):** Warm DB/Redis pools, pinned transactions, and credit-flow-controlled streams hosted directly in `dev0d` (`DBPoolBroker` v3).
- **Zero-Plaintext Streaming `DEV0ENC2` & Full MSSQL Parity (`v10.0.0`):** Streams backups via `io.Pipe()` directly into `WriteEncryptedBackupStreamFile` (zero plaintext `.sql.gz` on disk) and restores directly into `ImportSQLReader` while preserving `DEV0ENC1` restore; isolated `SHOWPLAN_XML` sessions and complete MSSQL DDL/data/dump parity.
- **SQL Query Plan Regression Diff (`v8.0.0`):** `DbPlanDiffPane` compares baseline and candidate `ExplainPlanResult` trees (cost delta, row delta, sequential-scan regressions, added/removed index usage, verdict & summary).

- **MariaDB & MSSQL drivers:** Built-in engine options with default ports (`mariadb`: `3306`, `mssql`: `1433`).
- **Inline FK lookup & jump (`v7.0.0`):** Debounced `DbFkAutocomplete` dropdown (capped at `50` parameterized rows across SQLite, MySQL/MariaDB, Postgres, and MSSQL) plus `Ctrl+Click` jump to the referenced table filtered by PK.
- **Visual multi-engine `EXPLAIN` (`v7.0.0`):** Normalized `ExplainPlanNode` tree (`DbExplainPane`) across Postgres `EXPLAIN (ANALYZE, FORMAT JSON)`, MySQL/MariaDB `EXPLAIN FORMAT=JSON`, SQLite `EXPLAIN QUERY PLAN`, and MSSQL `SHOWPLAN_XML` with cost/row bars and sequential-scan warnings (`confirmProd` enforced when `analyze=true` on production).
- **Repo SQL folder & parameterized prompts (`v7.0.0`):** Sync `.dev0/queries/*.sql` (`-- @dev0 name: ... connection: ...` frontmatter, path-traversal safe, included credential-free in `.dev0.bundle`), detect `:param` / `{{param}}` placeholders via `DbParamPromptDialog`, pin result tabs side-by-side, and format SQL via `formatter:sql` plugins.
- **Scheduled encrypted backups (`v7.0.0`):** Configure per-connection cron schedules (`keepLast`, target dir, **OS keyring passphrase ref only** — zero plaintext passphrases in SQLite or logs) with manual **Run now** inside **Backups**.
- **`Ctrl+P` Quick Jump & grid selection stats:** Debounced catalog search (`searchDBCatalog`) across connections, databases, and tables, plus compact footer stats (`count`, `numericCount`, `nullCount`, `distinctCount`, `sum`, `avg`, `min`, `max`).
- **Encrypted backups (`.sql.gz.enc`):** Toggle **Encrypt backup (AES-256-GCM `.sql.gz.enc`)** in **Export SQL…** or click **Restore encrypted…** in **Backups**. Passphrases are never persisted and are cleared immediately pre/post RPC.

## Export Database as SQL

Open **Export SQL…** from the **Database** tab or the toolbar `⋯` menu (`DbTransferDialog`) to generate a pure-Go streaming SQL dump without requiring external `mysqldump` or `pg_dump` binaries:

- Pick specific tables (with filter, select all/none)
- Toggle `CREATE DATABASE`, `DROP TABLE`, `CREATE TABLE`, `TRUNCATE`, and `INSERT data`
- Tune `INSERT` batch size and enable optional `.sql.gz` gzip compression
- Track live progress (`db:export-progress`) with traversal/symlink-safe output path validation

## Safe Mode & `confirmProd` Guardrails

Safe Mode is enabled by default (`safeModeDefault: true`):

- **Read-only connections (`RO`):** Block database create/drop, DDL apply, table `truncate`/`drop`/`optimize`, row writes/batch edits, and killing server processes.
- **Production connections (`PROD`):** Require explicit confirmation (`confirmProd = true`) for database create/drop, DDL apply, table `truncate`/`drop`/`optimize`, batch edits, `EXPLAIN ANALYZE`, and killing server processes.
- **Raw `WHERE` validation (`ValidateWhereClause`):** Rejects semicolons, SQL comments (`--`, `/*`), mutating/dangerous keywords (`INSERT`, `UPDATE`, `DELETE`, `DROP`, `ALTER`, `CREATE`, `TRUNCATE`, `GRANT`, `REVOKE`, `EXEC`, `INTO OUTFILE`, `LOAD_FILE`), and unbalanced quotes/parentheses before running.
- **System database protection:** `DropDatabase` blocks system catalogs (`mysql`, `information_schema`, `performance_schema`, `sys`, `postgres`, `template0`, `template1`).

## CLI & Read-Only MCP Tools

Inspect databases headlessly via `dev0.exe --cli db`:

```powershell
dev0.exe --cli db list
dev0.exe --cli db databases <connId>
dev0.exe --cli db objects <connId> [database]
dev0.exe --cli db schema <connId> <table> [database]
dev0.exe --cli db processes <connId>
dev0.exe --cli db query <connId> <sql> [--format json|csv|table]
dev0.exe --cli db diff <srcId> <tgtId> <table>
```

When the [Local MCP Bridge](./mcp.md) is enabled, three additional read-only tools are available:

- `db_list_databases` — list databases/catalogs visible on a saved connection
- `db_list_objects` — list tables, views, triggers, routines, and events (capped at `500` objects)
- `db_table_schema` — inspect full table structure (`columns`, `indexes`, `foreignKeys`, `triggers`, `CREATE` SQL; triggers capped at `200`)

See [Upgrading v10 → v11](../migration/v10-to-v11.md) for the v11.0 delta, [Upgrading v9 → v10](../migration/v9-to-v10.md) for v10.0, [Upgrading v8 → v9](../migration/v8-to-v9.md) for v9.0, [Upgrading v7 → v8](../migration/v7-to-v8.md) for v8.0, [Upgrading v6 → v7](../migration/v6-to-v7.md) for v7.0, [Upgrading v4/v5 → v6](../migration/v5-to-v6.md) for v6.0, and [Upgrading v4 → v5](../migration/v4-to-v5.md) for the v5.0 workbench transition.
