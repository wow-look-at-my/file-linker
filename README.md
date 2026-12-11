# file-linker

A daemon that finds same files in sets of directories and replaces the copies with hardlinks, so each file's data is on disk only once.

Each scan puts the files into buckets by filesystem and size. Only files of the same size are hashed: first the head and tail of each file, then the whole file with SHA-256. Each copy is then replaced by a hardlink to one kept file, with an atomic rename. A file that changed since the scan is not touched.

## Install

```bash
go install github.com/wow-look-at-my/file-linker@latest
```

## Use

```bash
file-linker check -c /etc/file-linker/config.json
```

```bash
file-linker once -c /etc/file-linker/config.json --dry-run
```

```bash
pm2 start ecosystem.config.js
```

- `check` checks the config and prints it with the defaults applied.
- `once` scans one time and exits 1 when any file had an error.
- `run` is the daemon. It scans every `interval`. `SIGHUP` (`pm2 reload` sends `SIGINT`, so use `pm2 sendSignal SIGHUP file-linker`) reads the config again and starts a scan. `SIGINT` and `SIGTERM` stop it.

## Config

See [`config.example.json`](config.example.json). Unknown keys are an error.

| Key | Default | Meaning |
| --- | --- | --- |
| `interval` | `"1h"` | Time between scans, as a Go duration. |
| `run_on_start` | `true` | Scan at once when the daemon starts. |
| `dry_run` | `false` | Log what would be linked, change nothing. |
| `min_size` | `4096` | Skip files smaller than this, in bytes. |
| `ignore_ownership` | `false` | Link files with a different owner, group or mode. |
| `hash_workers` | `2` | Files hashed at the same time. |
| `cache_file` | none | Keep hashes here between restarts. |
| `groups[].name` | `groupN` | Name in the logs. |
| `groups[].paths` | required | Absolute directories. Files link only inside one group. |
| `groups[].extensions` | all | Only these extensions, case ignored, dot optional. |
| `groups[].exclude` | none | Glob patterns on file and directory names to skip. |
| `groups[].min_size`, `groups[].ignore_ownership` | top level | Per-group override. |

A hardlink shares one inode, so all its paths share owner, mode and mtime. An edit through one path changes all of them. Only use this on data that is not edited in place, such as media or backups.

## License

MIT. Dependencies: [cobra](https://github.com/spf13/cobra) (Apache-2.0), [testify](https://github.com/stretchr/testify) (MIT, tests only).
