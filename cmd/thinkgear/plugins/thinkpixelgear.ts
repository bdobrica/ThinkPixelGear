import { randomUUID } from "node:crypto"
import { lstat, rename, unlink, writeFile } from "node:fs/promises"
import { Plugin } from "@opencode/plugin"

const source = new URL(import.meta.url)
const report = new URL("./.thinkpixelgear-capabilities", source)
const zai = new Set(["zai", "zai-coding-plan"])
const id = (value: string | undefined) => typeof value === "string" && /^[\w./:@+-]{1,120}$/.test(value)

export default Plugin.define({
  id: "thinkpixelgear",
  async setup(ctx) {
    const installed = await lstat(source).catch(() => undefined)
    if (!installed?.isFile()) return

    const hooks = { prompt: "unavailable", resolve: "unavailable" }
    const events = new AbortController()
    let primaryProvider = ""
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
      await ctx.session.hook("prompt", () => observe("prompt"))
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
