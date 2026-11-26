# agyplug

`agyplug` is a standalone Go CLI for managing Git and local [Antigravity](https://antigravity.google) plugins across a central store, global installs (`~/.gemini/config/plugins/`), and per-workspace installs (`<workspace>/.agents/plugins/`).

## How It Works

1. **Central Store:** Keeps one Git clone per plugin in `~/.local/share/agyplug/store/<id>/` (or tracks your local plugin folder in place).
2. **Safe Sync:** Copies plugin files (without `.git`, preserving executable permissions) into `~/.gemini/config/plugins/<id>/` or `<workspace>/.agents/plugins/<id>/`, replacing directories cleanly so partial writes cannot occur.
3. **Overwrite & Edit Protection:** Tracks where plugins are attached in `~/.local/share/agyplug/state.json` and records a `.agyplug.json` file in each synced copy so local edits and manually installed plugins are never overwritten unless `--force` is passed.
4. **Clean Git Status:** Automatically adds workspace plugin folders to `.git/info/exclude` (including Git worktrees) without touching tracked `.gitignore` files.
5. **One-Command Updates:** Running `agyplug update` pulls upstream changes once and updates every attached workspace and global copy.

## Build & Install

```bash
make build
make test
make install   # installs to ~/.local/bin/agyplug
```

## Quick Start

Manage a GitHub plugin per-workspace (for example `WeZZard/antigravity-cua-driver`):

```bash
# 1. Clone into the central store and attach to the current workspace
agyplug add WeZZard/antigravity-cua-driver --attach

# 2. Or add first, then attach to specific workspaces / globally
agyplug add WeZZard/antigravity-cua-driver
agyplug attach cua-driver --workspace ~/projects/app
agyplug attach cua-driver --global

# 3. Check for upstream updates without changing files
agyplug update --check

# 4. Pull upstream updates and re-sync every attached copy
agyplug update
```

## Commands

| Command | Aliases | Description |
| :--- | :--- | :--- |
| `agyplug add <source>` | `install` | Clone a Git source or register a local directory into the central store (`--id`/`--name`/`-n`/`--as`, `--ref`, `--subdir`, `-g/--global`, `-a/--attach`, `-w/--workspace`, `--cwd`, `--no-exclude`, `-f/--force`, `--json`). |
| `agyplug attach <id>` | `link`, `use` | Sync a stored plugin globally (`-g`) or into a workspace (`-w <dir>`, defaults to enclosing Git root or CWD). |
| `agyplug detach <id>` | `unlink` | Remove a synced target (and its `.git/info/exclude` entry) from global, workspace, or `--all` targets. |
| `agyplug update [id...]` | `up` | Fetch upstream changes, update store checkouts, and re-sync attached targets (`--check`/`--dry-run`, `--no-sync`, `--all`, `-f/--force`, `--json`). |
| `agyplug sync [id...]` | — | Re-sync attached targets from the local store/source without fetching remotes (`-g`, `-w`, `--cwd`, `--all`, `-f/--force`, `--json`). |
| `agyplug list` | `ls` | List plugins in the central store and summarize attachments (`-g/--global`, `-w`, `--cwd`, `--json`). |
| `agyplug status [id...]` | `info` | Inspect store revisions, component counts, and live per-attachment sync state and local edits (`--json`). |
| `agyplug remove <id>` | `rm`, `uninstall` | Remove a plugin from the store (`-f/--force` to detach first, `--keep-targets` to keep synced copies). Never deletes local source directories. |
| `agyplug validate [<id\|path>]` | — | Run built-in manifest/JSONC checks plus `agy plugin validate` when `agy` is installed (`--strict`, `--json`). |
| `agyplug doctor` | — | Audit store directories, missing workspaces, local edits, untracked copies, and duplicate plugin names (`--prune`, `--json`). |

## Supported Sources

- GitHub shorthand: `owner/repo`, `owner/repo@ref`, `github:owner/repo`, `github:owner/repo@ref`
- GitHub URLs (including monorepo subfolders): `https://github.com/<owner>/<repo>`, `https://github.com/<owner>/<repo>/tree/<ref>/<subdir>`
- Arbitrary Git URLs: `https://...`, `ssh://...`, `file://...`, `git@host:owner/repo`
- Local directories: `./my-plugin`, `/abs/path/to/plugin`, `~/dev/my-plugin`

## Environment Variables

- `AGYPLUG_DATA_DIR`: Override data directory (default: `$XDG_DATA_HOME/agyplug` or `~/.local/share/agyplug`).
- `AGYPLUG_GLOBAL_PLUGINS_DIR`: Override global Antigravity plugins directory (default: `~/.gemini/config/plugins`).

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
