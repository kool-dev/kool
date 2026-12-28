import { Plugin } from "@opencode/plugin"
import { realpath } from "node:fs/promises"
import path from "node:path"
import { strategy } from "./strategy.ts"

function contains(root: string, directory: string) {
  const rel = path.relative(root, directory)
  return rel !== ".." && !rel.startsWith(`..${path.sep}`) && !path.isAbsolute(rel)
}

const directory = { type: "string", description: "Absolute Kool workspace path." }
const result = { type: "object", properties: { directory }, required: ["directory"] }
const options = { namespace: "kool", codemode: true }

export default Plugin.define({
  id: "kool.workspaces",
  async setup(ctx) {
    const backend = strategy(ctx.options)
    await ctx.worktree.transform(editor => editor.add(backend))

    async function inventory(sessionID: string) {
      const { projectID, location } = await ctx.session.get({ sessionID })
      await ctx.worktree.refresh({ projectID })
      const entries = await ctx.worktree.list({ projectID })
      const workspaces = entries.filter(e => e.strategy === backend.id).map(e => ({ directory: e.directory }))
      return { projectID, location, entries, workspaces }
    }

    await ctx.tool.transform(editor => {
      editor.namespace({ name: "kool", description: "Manage independent Kool workspaces for this project." })
      editor.add({
        name: "worktree_create", options: { ...options, pinned: true },
        description: "Copy the current checkout, including ignored files and uncommitted edits, into a Kool workspace.",
        input: { type: "object", properties: { name: { type: "string" } }, additionalProperties: false },
        output: result,
        async execute(input, tool) {
          const { projectID, location, entries } = await inventory(tool.sessionID)
          const cwd = await realpath(location.directory)
          const source = entries.filter(e => contains(e.directory, cwd))
            .sort((a, b) => b.directory.length - a.directory.length)[0]
          if (!source) throw new Error("Session is outside this project's known checkouts")
          if (source.strategy && source.strategy !== backend.id) throw new Error("Create from the primary checkout or a Kool workspace")
          const { name } = input as { name?: string }
          const created = await ctx.worktree.create({ projectID, from: source.directory, name })
          return { output: { directory: created.directory }, content: `Created ${created.directory}. Use opencode.session.move to enter it.` }
        },
      })
      editor.add({
        name: "worktree_list", options, description: "Refresh and list Kool workspaces for this project.",
        input: { type: "object", properties: {}, additionalProperties: false },
        output: { type: "object", properties: { workspaces: { type: "array", items: result } }, required: ["workspaces"] },
        async execute(_, tool) {
          const { workspaces } = await inventory(tool.sessionID)
          return { output: { workspaces }, content: workspaces.map(w => w.directory).join("\n") || "No Kool workspaces." }
        },
      })
      editor.add({
        name: "worktree_remove", options,
        description: "Delete a Kool workspace and its local history. Set force only after the user confirms data loss.",
        input: { type: "object", properties: { directory, force: { type: "boolean" } }, required: ["directory"], additionalProperties: false },
        output: result,
        async execute(input, tool) {
          const { directory, force } = input as { directory: string; force?: boolean }
          if (!path.isAbsolute(directory) || force !== true) throw new Error("Provide an absolute path and confirm removal with force")
          const { projectID, location, workspaces } = await inventory(tool.sessionID)
          const target = await realpath(directory)
          if (!workspaces.some(w => path.relative(w.directory, target) === "")) throw new Error("Unknown Kool workspace")
          if (contains(target, await realpath(location.directory))) throw new Error("Move this session out of the workspace first")
          await ctx.permission.assert({
            action: "kool.remove", resources: [target], sessionID: tool.sessionID, agent: tool.agent,
            source: { type: "tool", messageID: tool.messageID, id: tool.id },
          })
          await ctx.worktree.remove({ projectID, directory: target, force: true })
          return { output: { directory: target }, content: `Removed ${target}` }
        },
      })
    })
  },
})
