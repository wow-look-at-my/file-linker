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
- `run` is the daemon. It scans every `interval`. `SIGHUP` (`pm2 sendSignal SIGHUP file-linker`) reads the config again and starts a scan. `SIGINT` and `SIGTERM` stop it.

## Config

[`config.schema.json`](config.schema.json) describes every key and holds the defaults. The binary embeds it and reads the defaults from it, and `file-linker schema` prints it. Unknown keys are an error. Only `groups` is required:

```json
{
	"$schema": "https://raw.githubusercontent.com/wow-look-at-my/file-linker/master/config.schema.json",
	"groups": [
		{"name": "media", "paths": ["/srv/media", "/srv/downloads"], "extensions": ["mkv", "mp4"]}
	]
}
```

A hardlink shares one inode, so all its paths share owner, mode and mtime. An edit through one path changes all of them. Only use this on data that is not edited in place, such as media or backups.

## License

MIT. Dependencies: [cobra](https://github.com/spf13/cobra) (Apache-2.0), [testify](https://github.com/stretchr/testify) (MIT, tests only).
