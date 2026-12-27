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

type Selection = { providerID: string; id: string; variant?: string }
type Admission = { schema: 1; status: string; selection?: Selection }
type Turn = {
  messageID: string
  expires: number
  choice?: Selection
  native?: Selection
}

function sameSelection(a: Selection, b: Selection) {
  return a.providerID === b.providerID && a.id === b.id && a.variant === b.variant
}

function matchesTurn(messages: readonly { type: string; id: string }[], turn: Turn) {
  let matched = false
  for (let i = messages.length - 1; i >= 0; i--) {
    const message = messages[i]
    if (message.type === "idle") break
    if (message.type === "user") {
      if (matched || message.id !== turn.messageID) return false
      matched = true
    } else if (!matched && (!turn.native || message.type !== "assistant")) {
      return false
    }
  }
  return matched
}

function admit(directory: string, sessionID: string, messageID: string, text: string | undefined, signal: AbortSignal) {
  if (!id(sessionID) || !id(messageID) || typeof text !== "string" || !text.trim() ||
      Buffer.byteLength(text) > 64 * 1024 || !isAbsolute(directory) || signal.aborted) return
  const request = JSON.stringify({ schema: 1, event: "prompt", sessionID, messageID, directory, text })
  if (Buffer.byteLength(request) > 512 * 1024) return

  // The scorer only needs the user's config and state roots. Never inherit provider credentials.
  const env = Object.fromEntries(["HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"]
    .map((key) => [key, process.env[key]])
    .filter(([, value]) => typeof value === "string" && isAbsolute(value)))
  return new Promise<Admission | undefined>((resolve) => {
    const child = spawn(thinkgearBinary, ["__opencode-admission"], {
      cwd: directory, env, stdio: ["pipe", "pipe", "ignore"],
      timeout: 1500, killSignal: "SIGKILL", signal,
    })
    let response = ""
    let oversized = false
    child.stdout.on("data", (chunk: Buffer) => {
      if (response.length + chunk.length > 512) {
        oversized = true
        child.kill("SIGKILL")
        return
      }
      response += chunk.toString("utf8")
    })
    child.stdin.on("error", () => {})
    child.on("error", () => resolve(undefined))
    child.on("close", (code) => {
      if (code !== 0 || oversized) return resolve(undefined)
      try {
        const reply = JSON.parse(response)
        if (reply?.schema === 1 && ["recorded", "duplicate", "skipped"].includes(reply.status)) {
          return resolve(reply)
        }
      } catch {
        // An invalid reply leaves the host selection in place.
      }
      resolve(undefined)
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
    const turns = new Map<string, Turn>()
    const stillInstalled = async () => {
      const current = await lstat(source)
      return !events.signal.aborted && current.ino === installed.ino && current.dev === installed.dev
    }
    let primaryProvider = ""
    let admissionBridge = false
    let routingEligible = false
    let lastOverride: Selection | undefined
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
          routingEligible,
          lastOverride,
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
          if (await stillInstalled()) {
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
        // Superseding a draft removes its choice immediately. The resolver
        // will still require exactly one delivered user message.
        turns.delete(sessionID)
        if (admissionsInFlight >= 8) return
        const turn: Turn = { messageID, expires: Date.now() + 5 * 60_000 }
        for (const [session, entry] of turns) {
          if (!entry.native && entry.expires <= Date.now()) turns.delete(session)
        }
        if (turns.size < 128) turns.set(sessionID, turn)
        admissionsInFlight++
        try {
          if (!await stillInstalled()) return
          const reply = await admit(ctx.location.directory, sessionID, messageID, prompt?.text, events.signal)
          if (reply && !admissionBridge) {
            admissionBridge = true
            sample()
          }
          const choice = reply?.selection
          if (reply?.status === "recorded" && choice && zai.has(choice.providerID) && id(choice.id) &&
              (choice.variant === undefined || id(choice.variant))) {
            turn.choice = choice
            routingEligible = true
            sample()
          }
        } catch {
          // A scoring failure leaves the native draft alone.
        } finally {
          if (!turn.choice && turns.get(sessionID) === turn) turns.delete(sessionID)
          admissionsInFlight--
        }
      })
      hooks.prompt = "registered"
    } catch {}
    try {
      await ctx.session.hook("experimental.model.resolve", async (event) => {
        if (event.kind !== "primary") return
        const { sessionID, model } = event
        const provider = id(model?.providerID) ? model.providerID : ""
        if (provider !== primaryProvider) {
          primaryProvider = provider
          sample()
        }
        observe("resolve")

        const turn = turns.get(sessionID)
        const choice = turn?.choice
        if (!choice) return
        let matched = false
        try {
          if (choice.providerID !== provider || (turn.native && !sameSelection(turn.native, model)) ||
              (!turn.native && turn.expires <= Date.now())) return
          const options = { signal: AbortSignal.timeout(750) }
          const [messages, catalog, installed] = await Promise.all([
            ctx.session.context({ sessionID }, options),
            ctx.model.list(undefined, options),
            stillInstalled(),
          ])
          if (!installed || turns.get(sessionID) !== turn || !matchesTurn(messages, turn)) return

          const models = catalog.data.filter((m) => m.enabled && m.providerID === provider)
          const original = models.find((m) => m.id === model.id)
          const target = models.find((m) => m.id === choice.id)
          if (!original || !target || (choice.variant && !target.variants.some((v) => v.id === choice.variant))) return
          if (original.id !== target.id && (
            target.settings?.baseURL !== original.settings?.baseURL ||
            (original.capabilities.tools && !target.capabilities.tools) ||
            !original.capabilities.input.every((type) => target.capabilities.input.includes(type)) ||
            !original.capabilities.output.every((type) => target.capabilities.output.includes(type)) ||
            !target.limit.context || target.limit.context < original.limit.context ||
            (target.limit.input ?? target.limit.context) < (original.limit.input ?? original.limit.context)
          )) return

          matched = true
          turn.native = model
          const variant = choice.variant ?? (model.id === choice.id ? model.variant : undefined)
          const selection = { providerID: provider, id: choice.id, ...(variant ? { variant } : {}) }
          if (!sameSelection(model, selection)) {
            event.model = selection
            lastOverride = selection
            sample()
          }
        } catch {
          // A failed readback leaves OpenCode's selection in place.
        } finally {
          if (!matched && turns.get(sessionID) === turn) turns.delete(sessionID)
        }
      })
      hooks.resolve = "registered"
    } catch {}
    sample()
    void (async () => {
      const types = ["model.updated", "session.execution.succeeded", "session.execution.failed",
        "session.execution.interrupted", "session.inbox.cancelled", "session.deleted"] as const
      for await (const event of ctx.event.subscribe({ types: [...types], signal: events.signal })) {
        if (event.type === "model.updated") {
          if (event.location?.directory === ctx.location.directory) sample()
          continue
        }
        const turn = turns.get(event.data.sessionID)
        if (!turn) continue
        if (event.type === "session.inbox.cancelled" ? event.data.inboxID === turn.messageID :
            event.type === "session.deleted" || turn.native) turns.delete(event.data.sessionID)
      }
    })().catch(() => {})
    return () => {
      events.abort()
      turns.clear()
    }
  },
})
