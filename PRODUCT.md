# dev0 — Product Truth (`PRODUCT.md`)

Factual product reference for engineering and design decisions.

## What dev0 Is

`dev0` is a lightweight, Docker-free, local-first desktop development workbench built with Go (`1.26`), Wails `v3.1.0`, Svelte `5`, and TypeScript. It is Windows-first (per-user installer, WebView2, Windows Credential Manager, ConPTY) with native Linux and macOS support.

- **Interaction Mode:** **Operate** — high-density, keyboard-first daily-driver workbench. Zero marketing copy, zero onboarding walls, zero telemetry, zero required accounts.
- **Architecture:** Local GUI shell + 13 self-contained full-stack modules, optional headless per-user `dev0d` background daemon (Windows Named Pipe with current-user SDDL DACL or `0600` Unix domain socket; zero TCP listener), opt-in pure-Go reverse proxy + PHP FastCGI (`internal/proxy/`), and declarative `.dev0.json` workspaces.

## Target Users

Full-stack, backend, and PHP/Node/Go developers who maintain multiple local web projects, SQL/Redis databases, SSH servers, and remote devboxes on their workstation and want fast, inspectable, native tooling without container overhead.

## Core Tasks & Modules

1. **Local Stack (`services`, `sites`, `workspaces`):** Manage local daemons (Nginx, Caddy, Apache, MySQL, Postgres, Redis, Mailpit, PHP-CGI pools), discover/serve `*.test` sites with local per-user CA TLS and `.env`/task helpers, and switch/validate `.dev0.json` workspaces with `.dev0.lock` drift checks.
2. **Data & API (`database`, `redis`, `http`):** Browse schemas, run SQL with Safe Mode & `confirmProd`, inspect/edit rows and DDL, explore Redis keys/stats/slowlog/PubSub, test HTTP/GraphQL/WS/SSE endpoints, and capture local HTTP traffic & webhooks.
3. **Remote & Shell (`terminal`, `ssh`, `remotes`):** Run split interactive PTY shells and command runners, manage SSH hosts, SFTP, and local/remote/SOCKS tunnels, and supervise trusted Remote SSH Devboxes (`systemd --user` / `supervisord`) with loopback-only tunnels.
4. **Inspect & Code (`logs`, `reviews`, `plugins`):** Tail and filter structured service/site logs, review and merge multi-forge PRs/MRs (GitHub, GitLab, Bitbucket, Gitea/Forgejo, Azure DevOps), and run opt-in SHA-256-approved Tier A JSON packs and Tier B stdio JSON-RPC plugins.
5. **Configuration & Safety (`settings`):** Manage themes, density, runtime paths, Safe Mode, encrypted profile sync, `.dev0.vault` secrets, module visibility, and the opt-in loopback MCP Hub.

## Non-Negotiable Product Invariants

- **Never elevate the main GUI process:** Privileged hosts-file writes are isolated to one-shot `--sync-hosts`; local CA trust runs per-user (`certutil -user`).
- **OS Keyring for all secrets:** Tokens, SSH passphrases/passwords, and DB/Redis credentials never touch `config.json` or SQLite.
- **Fail-closed trust:** Workspaces (`.dev0.json`), Remote Devboxes, and Plugins require explicit user approval pinned by SHA-256; any hash drift invalidates trust.
- **Production safety:** Safe Mode, read-only locks, and `confirmProd` guardrails protect mutating DB, Redis, SSH, Remote, and MCP actions.

## Explicit Non-Goals

- Not a Docker, container runtime, or virtual machine manager.
- Not a cloud-hosted SaaS platform, telemetry collector, or account-gated product.
- Not a general-purpose code editor or IDE replacement (integrates with the user's editor).
- Not an always-elevated system service or network-exposed control plane.
