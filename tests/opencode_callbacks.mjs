// Drive callback orderings that the OpenCode REST API cannot schedule precisely.
import assert from "node:assert/strict"
import childProcess, { execFileSync } from "node:child_process"
import { createHash } from "node:crypto"
import { mkdtemp, mkdir, readFile, readdir, rm, writeFile } from "node:fs/promises"
import { registerHooks, syncBuiltinESMExports } from "node:module"
import { tmpdir } from "node:os"
import { join, resolve } from "node:path"
import { PassThrough } from "node:stream"
import { pathToFileURL } from "node:url"

assert.equal(process.argv.length, 3, "Usage: node tests/opencode_callbacks.mjs /path/to/thinkgear")
const gear = resolve(process.argv[2])
const root = await mkdtemp(join(tmpdir(), "thinkgear-opencode-callbacks-"))
const repo = join(root, "repo")
const config = join(root, "config")
const state = join(root, "state")
const handlers = new Map()
const events = new PassThrough({ objectMode: true })
const providerID = "zai-coding-plan"
const native = { providerID, id: "glm-5.3-flash", variant: "max" }
const routed = { ...native, variant: "high" }
const sessionID = "synthetic-session"
const model = { providerID, id: native.id, enabled: true, variants: [{ id: "high" }, { id: "max" }] }

let unload
let gate
let helperStarts = 0
const spawn = childProcess.spawn
try {
  await mkdir(repo)
  await writeFile(join(repo, "README.md"), "# Synthetic checkout\n")
  const env = { PATH: process.env.PATH, HOME: root, XDG_CONFIG_HOME: config, XDG_STATE_HOME: state }
  execFileSync("git", ["init", "-q"], { cwd: repo, env })
  for (const [key, value] of Object.entries(env)) process.env[key] = value
  for (const args of [["config", "init"], ["install", "opencode"]]) {
    execFileSync(gear, args, { cwd: repo, env, timeout: 5000 })
  }
  const policyPath = join(config, "thinkgear", "thinkgear.toml")
  await writeFile(policyPath, await readFile(policyPath, "utf8") + `
[opencode]
checkout = ${JSON.stringify(repo)}
provider = "${providerID}"
[opencode.low]
id = "${native.id}"
variants = ["high"]
`)

  // Run the real Go helper and hold its close notification after it exits.
  childProcess.spawn = (...args) => {
    const child = spawn(...args)
    helperStarts++
    if (gate) {
      const { ready, release } = gate
      gate = undefined
      const emit = child.emit.bind(child)
      child.emit = (type, ...values) => {
        if (type !== "close") return emit(type, ...values)
        ready.resolve(values[0])
        void release.promise.then(() => emit(type, ...values))
        return true
      }
    }
    return child
  }
  syncBuiltinESMExports()
  const loader = registerHooks({
    resolve(specifier, context, next) {
      if (specifier === "@opencode/plugin") {
        return { url: "data:text/javascript,export const Plugin = { define: value => value }", shortCircuit: true }
      }
      return next(specifier, context)
    },
  })
  const pluginPath = join(config, "opencode", "plugins", "thinkpixelgear", "index.ts")
  let plugin
  try {
    plugin = (await import(pathToFileURL(pluginPath))).default
  } finally {
    loader.deregister()
  }
  let currentID
  unload = await plugin.setup({
    app: { version: "fixture" },
    location: { directory: repo },
    model: { list: async () => ({ data: [model] }), default: async () => ({ data: native }) },
    session: {
      hook: async (name, handler) => { handlers.set(name, handler) },
      context: async () => [{ type: "user", id: currentID }],
      get: async () => ({ location: { directory: repo } }),
    },
    event: {
      async *subscribe() {
        for await (const { event, handled } of events) {
          yield event
          handled()
        }
      },
    },
  })
  const prompt = messageID => handlers.get("prompt")({
    sessionID, messageID, prompt: { text: "Fix a typo in README.md in theory only." },
  })
  const select = async messageID => {
    currentID = messageID
    const event = { kind: "primary", sessionID, model: { ...native } }
    await handlers.get("experimental.model.resolve")(event)
    return event.model
  }
  async function whileReturning(messageID, check) {
    const ready = Promise.withResolvers()
    const release = Promise.withResolvers()
    gate = { ready, release }
    const admission = prompt(messageID)
    // Fail explicitly if the helper never started or returned.
    const timer = setTimeout(() => ready.reject(new Error("No helper response")), 4000)
    try {
      assert.equal(await ready.promise, 0)
      await check()
    } finally {
      clearTimeout(timer)
      release.resolve()
      await admission
    }
  }

  let duplicate
  await whileReturning("duplicate", async () => {
    let returned = false
    duplicate = prompt("duplicate")
    void duplicate.then(() => { returned = true })
    await Promise.resolve()
    assert.equal(returned, false, "an in-flight duplicate completed before the owning scorer")
  })
  await duplicate
  assert.equal(helperStarts, 1, "an in-flight duplicate started another scorer")
  await prompt("duplicate")
  assert.equal(helperStarts, 1, "a duplicate replaced the recorded recommendation")
  assert.deepEqual(await select("duplicate"), routed)

  await prompt("sibling")
  let cancelledRepeat
  await whileReturning("cancelled", async () => {
    const { promise, resolve: handled } = Promise.withResolvers()
    events.write({ event: {
      type: "session.inbox.cancelled", data: { sessionID, inboxID: "cancelled" }, durable: { seq: 1 },
    }, handled })
    await promise
    cancelledRepeat = prompt("cancelled")
  })
  await cancelledRepeat
  // Even a resolver readback naming the cancelled ID must leave the native choice alone.
  assert.deepEqual(await select("cancelled"), native)
  assert.deepEqual(await select("sibling"), routed)
  assert.equal(helperStarts, 3)
  const history = join(state, "thinkgear", "history")
  const journals = (await readdir(history)).filter(name => name.endsWith(".jsonl"))
  assert.equal(journals.length, 1)
  const records = (await readFile(join(history, journals[0]), "utf8")).trim().split("\n").map(JSON.parse)
  const digest = messageID => createHash("sha256").update(sessionID + "\0" + messageID).digest("hex")
  assert.deepEqual(records.map(record => record.admission_id), ["duplicate", "sibling", "cancelled"].map(digest))
  assert.ok(records.every(record => record.dispatch === "opencode_shadow"))
  console.log("OpenCode callback duplicate admission and cancellation during scorer return passed.")
} finally {
  unload?.()
  events.destroy()
  childProcess.spawn = spawn
  syncBuiltinESMExports()
  await rm(root, { recursive: true, force: true })
}
