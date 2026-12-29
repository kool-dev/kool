import { expect, test } from "bun:test"
import { mkdtemp, mkdir, readFile, rm, writeFile, watch } from "node:fs/promises"
import path from "node:path"
import plugin from "../src/index.ts"
import { strategy } from "../src/strategy.ts"

const executable = path.resolve(import.meta.dir, "../../../integration", process.platform === "win32" ? "kool.exe" : "kool")
const context = { signal: new AbortController().signal }

test("abort cancels the hook and its child before reporting failure", async () => {
  const home = await mkdtemp(path.join(import.meta.dir, "test-"))
  const root = path.join(home, "project")
  const controller = new AbortController()
  try {
    await mkdir(root)
    await writeFile(path.join(root, "kool.yml"), "workspaces: {hooks: {precreate: python child.py}}")
    await writeFile(path.join(root, "child.py"), `import os,time
from pathlib import Path
Path("ready").write_text(str(os.getpid()))
time.sleep(30)
`)
    const backend = strategy({ executable, allowHooks: true, allowCopy: true })
    const events = watch(root, { signal: AbortSignal.timeout(4000) })
    const result = backend.create({ sourceDirectory: root, directory: "cancel" }, { signal: controller.signal })
    for await (const event of events) {
      if (event.filename === "ready" && (await readFile(path.join(root, "ready"), "utf8"))) break
    }
    controller.abort()
    await expect(result).rejects.toThrow()
    expect(await backend.list(root, context)).toHaveLength(1)
  } finally {
    controller.abort()
    await rm(home, { recursive: true, force: true })
  }
})

test("rejects invalid options, starting refs and cancelled requests", async () => {
  expect(() => strategy({ allowCopy: "true" })).toThrow()
  expect(() => strategy({ allowHooks: "true" })).toThrow()
  expect(() => strategy({ executable: "./kool" })).toThrow()
  expect(() => strategy({ copyAll: true })).toThrow()
  const backend = strategy({ executable })
  await expect(backend.create({ sourceDirectory: ".", directory: "test", branch: "main" }, context)).rejects.toThrow()
  await expect(backend.list(".", { signal: AbortSignal.abort() })).rejects.toThrow()
})

test("tools use session checkout, protect active and foreign workspaces, and require explicit removal", async () => {
  const home = await mkdtemp(path.join(import.meta.dir, "test-"))
  try {
    const root = path.join(home, "sample project")
    await mkdir(root)
    const location = { directory: root }
    let backend!: ReturnType<typeof strategy>
    const tools = new Map<string, (input: object, tool: object) => Promise<any>>()
    let allowed = false
    const worktree = {
      transform: (fn: Function) => fn({ add: (value: typeof backend) => { backend = value } }),
      refresh: async () => {},
      list: async () => [
        { directory: root },
        { directory: home, strategy: "git" },
        ...(await backend.list(root, context)).filter(e => e.type === "worktree").map(e => ({ ...e, strategy: "kool" })),
      ],
      create: ({ from, name }: { from: string; name: string }) =>
        backend.create({ sourceDirectory: from, directory: path.join(home, name) }, context),
      remove: (input: { directory: string; force: boolean }) => backend.remove(input, context),
    }
    await plugin.setup({
      options: { executable, allowCopy: true },
      worktree,
      session: { get: async () => ({ projectID: "project", location }) },
      permission: { assert: async () => { if (!allowed) throw new Error("denied") } },
      tool: { transform: (fn: Function) => fn({
        namespace() {},
        add: ({ name, execute }: any) => tools.set(name, execute),
      }) },
    } as any)
    expect([...tools.keys()].sort()).toEqual(["worktree_create", "worktree_list", "worktree_remove"])
    const run = (action: string, args = {}) => tools.get(`worktree_${action}`)!(args, { sessionID: "session" })
    expect((await run("list")).output.workspaces).toEqual([])
    await writeFile(path.join(root, "kool.yml"), "workspaces: {hooks: {precreate: 'exit 1', preremove: 'exit 1'}}")
    const trusted = strategy({ executable, allowCopy: true, allowHooks: true })
    await expect(trusted.create({ sourceDirectory: root, directory: "blocked" }, context)).rejects.toThrow("precreate")
    const first = (await run("create", { name: "first" })).output.directory
    await mkdir(path.join(first, "sub"))
    location.directory = path.join(first, "sub")
    await writeFile(path.join(first, "edit"), "unsaved")
    const second = (await run("create", { name: "second" })).output.directory
    expect(await readFile(path.join(second, "edit"), "utf8")).toBe("unsaved")
    await expect(run("remove", { directory: first, force: true })).rejects.toThrow("Move")
    await expect(run("remove", { directory: home, force: true })).rejects.toThrow("Unknown")
    await expect(run("remove", { directory: second })).rejects.toThrow("force")
    await expect(run("remove", { directory: second, force: true })).rejects.toThrow("denied")
    await expect(backend.remove({ directory: second, force: false }, context)).rejects.toMatchObject({ forceRequired: true })
    allowed = true
    location.directory = root
    await run("remove", { directory: first, force: true })
    expect((await run("list")).output.workspaces).toEqual([{ directory: second }])
    await run("remove", { directory: second, force: true })
  } finally {
    await rm(home, { recursive: true, force: true })
  }
})
