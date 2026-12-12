# file-linker

Go daemon (run under pm2) that replaces duplicate files with hardlinks. Build and test with `go-toolchain`, not bare `go`.

- `cmd/` -- cobra commands, one per file.
- `internal/config` -- JSON config. Unknown keys and bad values fail at load.
- `internal/linker` -- walk, bucket by (dev, size[, uid, gid, mode]), partial then full SHA-256, link via temp link plus rename. Never link a file whose inode, size or mtime changed since the scan.
- `config.schema.json` is the only source of config defaults: `main.go` embeds it and `config.NewLoader` reads its `default` values. Never hardcode a default in Go. A new config key needs a schema property.
