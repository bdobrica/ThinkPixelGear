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
  sessionID: string
  expires: number
  choice?: Selection
  native?: Selection
  deliverySequence?: number
}
type Message = {
  type: string
  id: string
  finish?: string
  time?: { created: number; completed?: number }
  error?: unknown
}

function sameSelection(a: Selection, b: Selection) {
  return a.providerID === b.providerID && a.id === b.id && a.variant === b.variant
}

function finished(message: Message | undefined, finish: string) {
  return message?.type === "assistant" && message.finish === finish &&
    typeof message.time?.completed === "number" && !message.error
}

function currentPrompt(messages: readonly Message[]) {
  let i = messages.length - 1
  while (finished(messages[i], "tool-calls")) i--
  const prompt = messages[i]
  let boundary = i - 1
  while (messages[boundary]?.type === "model-switched" || messages[boundary]?.type === "agent-switched") boundary--
  const before = messages[boundary]
  // OpenCode can drain the queue after a final reply without writing an idle
  // marker. A steer delivered during tool work has no such boundary.
  if (prompt?.type !== "user" || (before && before.type !== "idle" && !finished(before, "stop"))) return
  return { messageID: prompt.id, continuation: i < messages.length - 1 }
}

function turnKey(sessionID: string, messageID: string) {
  return sessionID + "\0" + messageID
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
    const admissions = new Map<string, Promise<void>>()
    const stillInstalled = async () => {
      const current = await lstat(source)
      return !events.signal.aborted && current.ino === installed.ino && current.dev === installed.dev
    }
    let primaryProvider = ""
    let admissionBridge = false
    let routingEligible = false
    let lastOverride: Selection | undefined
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
        const key = turnKey(sessionID, messageID)
        const admission = admissions.get(key)
        if (admission) return admission
        if (admissions.size >= 8) return
        const now = Date.now()
        for (const [key, entry] of turns) {
          if (!entry.native && entry.expires <= now) turns.delete(key)
        }
        if (turns.has(key)) return
        const turn: Turn = { sessionID, expires: now + 5 * 60_000 }
        if (turns.size < 128) turns.set(key, turn)
        const scoring = (async () => {
          try {
            if (!await stillInstalled()) return
            const reply = await admit(ctx.location.directory, sessionID, messageID, prompt?.text, events.signal)
            if (reply && !admissionBridge) {
              admissionBridge = true
              sample()
            }
            const choice = reply?.selection
            if (turns.get(key) === turn && reply?.status === "recorded" && choice &&
                zai.has(choice.providerID) && id(choice.id) &&
                (choice.variant === undefined || id(choice.variant))) {
              turn.choice = choice
              routingEligible = true
              sample()
            }
          } catch {
            // A scoring failure leaves the native draft alone.
          } finally {
            if (!turn.choice && turns.get(key) === turn) turns.delete(key)
            admissions.delete(key)
          }
        })()
        // Keep the scorer associated with this ID even if the draft is cancelled.
        admissions.set(key, scoring)
        return scoring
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

        const candidates = [...turns].filter(([, turn]) => turn.sessionID === sessionID && turn.choice)
        if (candidates.length === 0) return
        const active = candidates.find(([, turn]) => turn.native)?.[1]
        let matched: Turn | undefined
        let current: Turn | undefined
        try {
          const options = { signal: AbortSignal.timeout(750) }
          const [messages, session, catalog, installed] = await Promise.all([
            ctx.session.context({ sessionID }, options),
            ctx.session.get({ sessionID }, options),
            ctx.model.list(undefined, options),
            stillInstalled(),
          ])
          if (!installed || session.location?.directory !== ctx.location.directory) return
          const prompt = currentPrompt(messages)
          if (!prompt) return
          const key = turnKey(sessionID, prompt.messageID)
          const turn = candidates.find(([candidate]) => candidate === key)?.[1]
          const choice = turn?.choice
          if (!turn || !choice || turns.get(key) !== turn) return
          current = turn
          if (choice.providerID !== provider || (turn.native && !sameSelection(turn.native, model)) ||
              (!turn.native && (prompt.continuation || turn.expires <= Date.now()))) return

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

          matched = turn
          turn.native = { ...model }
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
          // Retire the prior active choice when a different or ambiguous step
          // resolves. Other inbox drafts may still be waiting for delivery.
          for (const [key, turn] of candidates) {
            if (turn !== matched && (turn === active || turn === current) && turns.get(key) === turn) turns.delete(key)
          }
        }
      })
      hooks.resolve = "registered"
    } catch {}
    sample()
    void (async () => {
      const types = ["model.updated", "session.execution.succeeded", "session.execution.failed",
        "session.execution.interrupted", "session.inbox.delivered", "session.inbox.cancelled", "session.deleted"] as const
      for await (const event of ctx.event.subscribe({ types: [...types], signal: events.signal })) {
        if (event.type === "model.updated") {
          if (event.location?.directory === ctx.location.directory) sample()
          continue
        }
        const { sessionID } = event.data
        if (event.type === "session.inbox.cancelled" || event.type === "session.inbox.delivered") {
          const key = turnKey(sessionID, event.data.inboxID)
          if (event.type === "session.inbox.cancelled") turns.delete(key)
          else {
            const turn = turns.get(key)
            if (turn) turn.deliverySequence = event.durable.seq
          }
          continue
        }
        for (const [key, turn] of turns) {
          // A delayed terminal event must spare drafts delivered later or
          // still in the inbox. The transcript remains the resolver's authority.
          if (turn.sessionID === sessionID && (event.type === "session.deleted" ||
              (turn.deliverySequence !== undefined && turn.deliverySequence < event.durable.seq))) turns.delete(key)
        }
      }
    })().catch(() => {})
    return () => {
      events.abort()
      turns.clear()
    }
  },
})
