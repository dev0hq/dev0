# Migrating from Laragon or XAMPP

You do not need to reinstall PHP, MySQL, MariaDB, or Apache to try `dev0`. Existing installations can be detected automatically and run side-by-side (just avoid binding two web or database servers to the same port).

## Built-In Importer

Open **Settings** and run the external stack importer (`internal/importer`). It can scan:

- `C:\laragon`
- `D:\laragon`
- `C:\xampp`
- `D:\xampp`
- Any custom directory you select

The importer discovers existing `www` / `htdocs` project roots, merges them into `wwwRoots` in `%AppData%\dev0\config.json`, and can optionally install `services.d/apache.json` if your stack uses Apache.

## Auto-Detected Binary Paths

Built-in service manifests already include glob patterns for common Windows layouts:

| Service | Default `detectGlobs` |
| --- | --- |
| Nginx | `C:\laragon\bin\nginx\*\nginx.exe`, `D:\laragon\bin\nginx\*\nginx.exe` |
| PHP-CGI / FPM | `C:\laragon\bin\php\*\php-cgi.exe`, `D:\laragon\bin\php\*\php-cgi.exe` |
| MySQL / MariaDB | `C:\laragon\bin\mysql\*\bin\mysqld.exe`, `D:\laragon\bin\mysql\*\bin\mysqld.exe` |
| PostgreSQL | `C:\Program Files\PostgreSQL\*\bin\postgres.exe` |
| Redis | `C:\laragon\bin\redis\*\redis-server.exe`, `D:\laragon\bin\redis\*\redis-server.exe` |

Runtimes installed via Scoop, Chocolatey, or available on `PATH` are also discovered automatically.

## Running Side-by-Side Safely

1. Stop Laragon or XAMPP services bound to ports `80`, `443`, `3306`, `5432`, or `6379` before starting the same service inside `dev0`.
2. Run **Doctor** (`Ctrl+K` → **Run dev0 doctor diagnostics**) or `dev0.exe --cli doctor` to spot any port ownership conflicts.
3. Verify your sites list with `dev0.exe --cli sites` before running **Sync hosts** or **Sync vhosts**.

## Leaving Your Databases Untouched

`dev0` stores its own metadata (`dev0.db`), logs, backups, certificates, and downloaded runtimes under `%AppData%\dev0\`. It never overwrites your Laragon or XAMPP data directory.

Next: [Modules Overview](/guide/modules) or [Custom Services (`services.d`)](/guide/custom-services).
