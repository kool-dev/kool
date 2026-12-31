# Kool workspaces for OpenCode v2

This plugin lets OpenCode's worktree commands create and manage independent
Kool copies. It also exposes `kool.worktree_create`, `kool.worktree_list`
and `kool.worktree_remove` in Code Mode. The TypeScript adapter calls the [Go CLI](../../README.md)
directly. No Rift installation or per-project initialization is required.

## Configure

Build the CLI from this branch with `go build -o kool .`.
Add this entry to `plugins` in your
project or global `opencode.json`:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "plugins": [
    {
      "package": "/absolute/path/to/kool/plugins/opencode",
      "options": {
        "executable": "/absolute/path/to/kool/kool",
        "allowCopy": false,
        "allowHooks": false
      }
    }
  ]
}
```

Use a trusted absolute path (`C:/path/to/kool/kool.exe` on Windows)
or omit `executable` if `kool` on the server's PATH supports `kool workspace`.
For a published revision use `github:kool-dev/kool#REVISION::path:plugins/opencode`
as `package`. The plugin targets OpenCode 2.6.7. Use `/reload` to force a reload.

**The last registered worktree strategy wins.** Put Kool after Rift to keep
Rift available for removing its existing workspaces. OpenCode retains each
workspace's original owner. With multiple plugins enabled, their create tools
all use OpenCode's selected strategy. Remove the Kool entry to restore the
previous strategy after cleaning up Kool copies.

## Use

Ask OpenCode to “create a Kool workspace named `feature` and move this session
into it.” Creation and session movement are separate operations. The create
tool uses the checkout containing the session, even from a subdirectory.
OpenCode's generic creation command defaults to the canonical checkout.
Use the primary checkout or a Kool copy as the source. Linked Git worktrees
and starting refs are unsupported. Choose a unique name per project.

Kool keeps copies beside the original project in `.PROJECT.kool-workspaces/`,
even when OpenCode suggests a different location. Copies include `.git`,
uncommitted changes, ignored files and secrets. Creating from a copy makes
an independent sibling. Kool always includes ignored files; `allowCopy` only
controls whether to allow full file copies if cloning fails. Enable it on
NTFS and other filesystems without cloning, accounting for disk usage.

`kool.worktree_list` refreshes OpenCode's inventory, including copies created from the
CLI. Move your session back to the source before asking for removal. Save
changes and push local commits first. `kool.worktree_remove` requires the absolute
directory and `force: true`, checks `kool.remove` permissions, and refuses
the current session's workspace. Check for other sessions using it yourself.
Kool runs its normal stop and cleanup logic. To run [Kool workspace hooks](../../docs/15-Snippets/Workspaces.md#kool-workspace-hooks)
set `allowHooks: true` only for trusted projects. By default the plugin passes
`--no-hooks` for creation and removal. Rift hooks do not run.

## Test

From this directory after building `go build -o integration/kool .` at the repository root (append `.exe` on Windows):

```sh
bun install --frozen-lockfile
bun run typecheck
bun test
python3 test_host.py
```

The last test needs Git and OpenCode on PATH. It uses a disposable Linux
home and standalone OpenCode servers to verify persistent inventory, discovery,
creation from a copy, and removal without changing your OpenCode settings.
