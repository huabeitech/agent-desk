import assert from "node:assert/strict"
import { readFile } from "node:fs/promises"
import test from "node:test"
import vm from "node:vm"
import ts from "typescript"

test("two chat frames sharing session storage retain their own channel tokens", async () => {
  const source = await readFile(new URL("./im.ts", import.meta.url), "utf8")
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  const stored = new Map()
  const sessionStorage = {
    getItem: (key) => stored.get(key) ?? null,
    setItem: (key, value) => stored.set(key, value),
    removeItem: (key) => stored.delete(key),
  }
  const expiresAt = new Date(Date.now() + 3600000).toISOString()
  function frame(channelId) {
    const modules = {
      "@/lib/sdk/runtime-config": {
        readSupportChatRuntimeConfig: () => ({ channelId, externalId: "shared" }),
      },
      "@/lib/api/client": {
        request: async () => ({
          customerSessionToken: channelId,
          identityKey: "guest:shared",
          expiresAt,
        }),
      },
    }
    const api = {}
    vm.runInNewContext(outputText, {
      exports: api,
      process: { env: {} },
      window: { sessionStorage },
      require: (name) => modules[name] ?? {},
    })
    return api
  }
  const human = frame("human")
  const ai = frame("ai")
  await human.ensureCustomerSession()
  await ai.ensureCustomerSession()
  human.applyCustomerSessionRefresh({ customerSessionToken: "renewed", expiresAt })
  assert.equal(human.getCustomerSessionToken(), "renewed")
  assert.equal(ai.getCustomerSessionToken(), "ai")
  assert.equal(frame("human").getCustomerSessionToken(), "renewed")
})

test("only pre-handler session rejection can replay a chat request, once", async () => {
  const source = await readFile(new URL("./im.ts", import.meta.url), "utf8")
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  const stored = new Map()
  const sessionStorage = {
    getItem: (key) => stored.get(key) ?? null,
    setItem: (key, value) => stored.set(key, value),
    removeItem: (key) => stored.delete(key),
  }
  let exchanges = 0
  let sends = 0
  let mode = "rotate"
  const modules = {
    "@/lib/sdk/runtime-config": {
      readSupportChatRuntimeConfig: () => ({ channelId: "web", externalId: "one" }),
    },
    "@/lib/api/client": {
      request: async (path, init) => {
        if (path.endsWith("session_exchange")) {
          return { customerSessionToken: String(++exchanges), identityKey: "guest:one",
            expiresAt: new Date(Date.now() + 3600000).toISOString() }
        }
        sends++
        if (mode === "network") throw new Error("offline")
        if (mode === "reject" || init.headers.Authorization === "Bearer 1") {
          init.onResponse(new Response(null, { headers: { "X-Customer-Session-Rejected": "1" } }))
          throw new Error("rejected")
        }
        return "sent"
      },
    },
  }
  const api = {}
  vm.runInNewContext(outputText, {
    exports: api, process: { env: {} }, window: { sessionStorage }, require: name => modules[name] ?? {},
  })
  await api.ensureCustomerSession()
  assert.deepEqual(await Promise.all([api.sendImMessage({}), api.sendImMessage({})]), ["sent", "sent"])
  assert.equal(exchanges, 2)
  assert.equal(sends, 4)
  mode = "network"
  await assert.rejects(api.sendImMessage({}), /offline/)
  assert.equal(sends, 5)
  mode = "reject"
  await assert.rejects(api.sendImMessage({}), /rejected/)
  assert.equal(sends, 7)
})
