const thinkgearBinary = ""
import { spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { lstat, rename, unlink, writeFile } from "node:fs/promises"
import { isAbsolute } from "node:path"
import { Plugin } from "@opencode/plugin"

const source = new URL(import.meta.url)
const report = new URL("./.thinkpixelgear-capabilities", source)
const zai = new Set(["zai", "zai-coding-plan"])
const id = (value: string | undefined) => typeof value === "string" && /^[\w./:@+-]{1,120}$/.test(value)

function admit(directory: string, sessionID: string, messageID: string, text: string | undefined, signal: AbortSignal) {
  if (!id(sessionID) || !id(messageID) || typeof text !== "string" || !text.trim() ||
      Buffer.byteLength(text) > 64 * 1024 || !isAbsolute(directory) || signal.aborted) return
  const request = JSON.stringify({ schema: 1, event: "prompt", sessionID, messageID, directory, text })
  if (Buffer.byteLength(request) > 512 * 1024) return

  // The scorer only needs the user's config and state roots. Never inherit provider credentials.
  const env = Object.fromEntries(["HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"]
    .map((key) => [key, process.env[key]])
    .filter(([, value]) => typeof value === "string" && isAbsolute(value)))
  return new Promise<boolean>((resolve) => {
    const child = spawn(thinkgearBinary, ["__opencode-admission"], {
      cwd: directory, env, stdio: ["pipe", "pipe", "ignore"],
      timeout: 1500, killSignal: "SIGKILL", signal,
    })
    let response = ""
    let oversized = false
    child.stdout.on("data", (chunk: Buffer) => {
      if (response.length + chunk.length > 256) {
        oversized = true
        child.kill("SIGKILL")
        return
      }
      response += chunk.toString("utf8")
    })
    child.stdin.on("error", () => {})
    child.on("error", () => resolve(false))
    child.on("close", (code) => {
      if (code !== 0 || oversized) return resolve(false)
      try {
        const reply = JSON.parse(response)
        resolve(reply?.schema === 1 && ["recorded", "duplicate", "skipped"].includes(reply.status))
      } catch {
        resolve(false)
      }
    })
    child.stdin.end(request)
  })
}

export default Plugin.define({
  id: "thinkpixelgear",
  async setup(ctx) {
    const installed = await lstat(source).catch(() => undefined)
    if (!installed?.isFile()) return

    const hooks = { prompt: "unavailable", resolve: "unavailable" }
    const events = new AbortController()
    let primaryProvider = ""
    let admissionBridge = false
    let admissionsInFlight = 0
    let pending = Promise.resolve()
    let queued = false
    const sample = () => {
      if (queued || events.signal.aborted) return
      queued = true
      pending = pending.then(async () => {
        queued = false
        if (events.signal.aborted) return
        const [catalog, selected] = await Promise.all([
          ctx.model.list().catch(() => undefined),
          ctx.model.default().catch(() => undefined),
        ])
        const catalogModels = catalog?.data
        const catalogAvailable = Array.isArray(catalogModels)
        const models = (catalogAvailable ? catalogModels : [])
          .filter((model) => model.enabled && (zai.has(model.providerID) || zai.has(model.canonical ?? "")))
          .filter((model) => id(model.providerID) && id(model.id))
        const data = {
          schema: 1,
          version: ctx.app.version,
          hooks,
          defaultProvider: id(selected?.data?.providerID) ? selected?.data?.providerID : "",
          defaultModel: id(selected?.data?.id) ? selected?.data?.id : "",
          primaryProvider,
          admissionBridge,
          catalogAvailable,
          catalogTruncated: models.length > 128 || models.some((model) => model.variants.length > 32),
          models: models.slice(0, 128).map((model) => ({
            provider: model.providerID,
            id: model.id,
            variants: model.variants.map((variant) => variant.id).filter(id).slice(0, 32),
          })),
        }
        const temp = new URL("./.thinkpixelgear-capabilities-" + randomUUID(), source)
        try {
          await writeFile(temp, JSON.stringify(data), { flag: "wx", mode: 0o600 })
          const current = await lstat(source)
          if (!events.signal.aborted && current.ino === installed.ino && current.dev === installed.dev) {
            await rename(temp, report)
          }
        } finally {
          await unlink(temp).catch(() => {})
        }
      }).catch(() => {})
    }

    // A hook registration alone does not establish that the host invokes it.
    const observe = (hook: keyof typeof hooks) => {
      if (hooks[hook] === "observed") return
      hooks[hook] = "observed"
      sample()
    }
    try {
      await ctx.session.hook("prompt", async ({ sessionID, messageID, prompt }) => {
        observe("prompt")
        if (admissionsInFlight >= 8) return
        admissionsInFlight++
        try {
          const current = await lstat(source)
          if (current.ino !== installed.ino || current.dev !== installed.dev) return
          if (await admit(ctx.location.directory, sessionID, messageID, prompt?.text, events.signal) && !admissionBridge) {
            admissionBridge = true
            sample()
          }
        } catch {
          // A scoring failure leaves the native draft alone.
        } finally {
          admissionsInFlight--
        }
      })
      hooks.prompt = "registered"
    } catch {}
    try {
      await ctx.session.hook("experimental.model.resolve", ({ kind, model }) => {
        if (kind !== "primary") return
        const provider = id(model?.providerID) ? model.providerID : ""
        if (provider !== primaryProvider) {
          primaryProvider = provider
          sample()
        }
        observe("resolve")
      })
      hooks.resolve = "registered"
    } catch {}
    sample()
    void (async () => {
      for await (const event of ctx.event.subscribe({ types: ["model.updated"], signal: events.signal })) {
        if (event.location?.directory === ctx.location.directory) sample()
      }
    })().catch(() => {})
    return () => events.abort()
  },
})
