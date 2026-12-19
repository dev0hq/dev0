## Summary

<!-- What changed and why? Keep this concise. -->

## Changes

-

## Verification

- [ ] PR title matches Conventional Commits (`<type>(optional-scope): <summary <= 72 chars>`) and commits are signed (`commit.gpgsign=true`)
- [ ] `gofmt -l .`, `go vet ./...`, `golangci-lint run --timeout=5m`, `go test ./...`, and `go build -tags server -o build/bin/dev0-server-ci.exe .` pass (for Go changes)
- [ ] `cd frontend && npm run format:check && npm run lint && npm run lint:css && npm run check && npm test && npm run build` pass (for frontend changes)
- [ ] `wails3 generate bindings -ts -d frontend/bindings` and `go build -tags production -ldflags "-H windowsgui" -o build/bin/dev0.exe .` succeed (if Wails-bound methods or embedded assets changed)
- [ ] Secrets are never written to `config.json`, SQLite, or logs; no `frontend/dist/` or `build/bin/` artifacts are tracked
- [ ] UI changes checked in **dark**, **light**, and **compact** modes (attach screenshots below if applicable)

## Screenshots (UI changes)

<!-- Drag and drop light / dark screenshots here. -->

## Related Issues

<!-- e.g., Closes #12 -->
