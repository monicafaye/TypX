# AGENTS.md

TypX is a Go terminal editor for Typst forked from `zyedidia/micro` `v2.0.15`.

## Commands

```bash
go generate ./runtime          # regenerate embedded runtime/syntax/*.hdr after editing *.yaml
CGO_ENABLED=0 go build -trimpath ./cmd/typx
go test ./...                  # includes package boundary, lifecycle order, and E2E checks
CGO_ENABLED=1 go test -race ./...
```

## Domain constraints not enforced by tests

- **Main-loop thread safety**: `micro` core (`buffer`, `display`, `action.Tabs`, `action.InfoBar`, `tcell.Screen`) is single-threaded. Marshal all UI or buffer mutations from worker goroutines onto the main loop through `action.EnqueueUI`.
- **Offline degradation**: Keep editing and authoring features usable when `tinymist` is missing or `--no-lsp` is set.
- **Terminal graphics**: Pass `q=2` on Kitty transmit/delete sequences and emit `a=d` on cleanup; on Sixel/ConPTY, reset SGR (`\x1b[0m`) inside DEC Mode 2026 (`\x1b[?2026h` ... `\x1b[?2026l`) and defer redraws while `tab.IsResizing()` is true.
- **Sidebar highlight**: `micro` stores `cursor-line`'s color in the foreground slot; decompose `fg` and apply `.Background(fg)`.
- **Licensing**: Preserve existing MIT copyright notices (`LICENSE`, `LICENSE-MICRO`, `LICENSE-THIRD-PARTY`).
