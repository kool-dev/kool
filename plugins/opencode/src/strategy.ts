import { Worktree } from "@opencode/plugin"
import type { WorktreeDefinition } from "@opencode/plugin/promise/worktree"
import { execFile } from "node:child_process"
import { readFile, realpath } from "node:fs/promises"
import path from "node:path"
import { promisify } from "node:util"

const run = promisify(execFile)

export function strategy(options: Record<string, unknown> = {}): WorktreeDefinition {
  for (const key of Object.keys(options)) {
    if (!["executable", "allowCopy", "allowHooks"].includes(key)) throw new Error(`Unknown Kool option: ${key}`)
  }
  const { executable = "kool", allowCopy = false, allowHooks = false } = options
  if (typeof executable !== "string" || !executable.trim() || executable.includes("\0") ||
      (path.basename(executable) !== executable && !path.isAbsolute(executable))) {
    throw new Error("Use a command name or an absolute path for the Kool executable")
  }
  if (typeof allowCopy !== "boolean") throw new Error("allowCopy must be a boolean")
  if (typeof allowHooks !== "boolean") throw new Error("allowHooks must be a boolean")
  const command = executable

  async function workspace(cwd: string, signal: AbortSignal, ...args: string[]) {
    signal.throwIfAborted()
    if (!allowHooks && args[0] !== "list") args.push("--no-hooks")
    try {
      const pending = run(command, ["--output=json", "workspace", ...args], {
        cwd, windowsHide: true, encoding: "utf8",
        env: { ...process.env, KOOL_CANCEL_ON_EOF: "1", KOOL_TOOL_JOB: "1" },
      })
      const abort = () => pending.child.stdin?.end()
      signal.addEventListener("abort", abort, { once: true })
      const { stdout } = await pending.finally(() => signal.removeEventListener("abort", abort))
      signal.throwIfAborted()
      if (args[0] !== "remove") return JSON.parse(stdout) as unknown
    } catch (error) {
      signal.throwIfAborted()
      const message = error instanceof Error ? error.message : String(error)
      throw new Worktree.OperationError({ message: `Kool workspace ${args[0]}: ${message}` })
    }
  }

  return {
    id: "kool",
    async create({ sourceDirectory, directory, branch }, { signal }) {
      if (branch) throw new Worktree.OperationError({ message: "Kool copies the current checkout; omit the starting ref." })
      const name = path.basename(directory)
      const result = await workspace(sourceDirectory, signal, "create", name, ...(allowCopy ? ["--copy"] : []))
      if (typeof result !== "string" || !path.isAbsolute(result) || path.basename(result) !== name) {
        throw new Worktree.OperationError({ message: "Invalid workspace path returned by Kool" })
      }
      return { directory: path.normalize(result) }
    },
    async list(sourceDirectory, { signal }) {
      const paths = await workspace(sourceDirectory, signal, "list")
      if (!Array.isArray(paths) || !paths.every(p => typeof p === "string" && path.isAbsolute(p))) {
        throw new Worktree.OperationError({ message: "Invalid Kool workspace inventory" })
      }
      return [
        { directory: sourceDirectory, type: "root" },
        ...paths.map(p => ({ directory: path.normalize(p), type: "worktree" as const })),
      ]
    },
    async remove({ directory, force }, { signal }) {
      if (!force) throw new Worktree.OperationError({
        message: "Removing a Kool workspace discards all changes and local commits. Confirm forced removal.",
        forceRequired: true,
      })
      // OpenCode provides only the destination. Verify the reverse mapping
      // before handing off to Kool's locked registration and identity checks.
      const registry = path.dirname(directory)
      const source = await readFile(path.join(registry, ".source"), { encoding: "utf8", signal })
      const expected = path.join(path.dirname(source), `.${path.basename(source)}.kool-workspaces`)
      if (!path.isAbsolute(source) || path.relative(expected, registry) !== "" ||
          path.relative(await realpath(source), source) !== "" ||
          path.relative(await realpath(directory), directory) !== "") {
        throw new Worktree.OperationError({ message: "Unrelated Kool workspace registry" })
      }
      await workspace(source, signal, "remove", path.basename(directory), "--force")
    },
  }
}
