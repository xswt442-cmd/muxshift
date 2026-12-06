import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import vm from "node:vm";

const backgroundSource = await readFile(
  new URL("../background.js", import.meta.url),
  "utf8",
);

function createBackgroundHarness({
  health,
  handoff = null,
  pendingImports = [],
  fetchHandler = null,
  beforeRemove = null,
} = {}) {
  const activeTarget = {
    id: 7,
    windowId: 3,
    url: "https://example.test/live",
    documentId: "document-7",
  };
  const storedValues = { pendingImports: structuredClone(pendingImports) };
  if (handoff) storedValues.handoff = structuredClone(handoff);
  const fetchCalls = [];
  const removed = [];

  const chrome = {
    runtime: {
      id: "test-extension",
      onMessage: { addListener() {} },
    },
    storage: {
      local: {
        async get(key) {
          const keys = Array.isArray(key) ? key : [key];
          return Object.fromEntries(keys.map(name => [name, structuredClone(storedValues[name])]));
        },
        async set(values) {
          for (const [key, value] of Object.entries(values)) {
            storedValues[key] = structuredClone(value);
          }
        },
        async remove(key) {
          const keys = Array.isArray(key) ? key : [key];
          if (beforeRemove) await beforeRemove();
          await new Promise(resolve => setTimeout(resolve, 0));
          removed.push(...keys);
          for (const name of keys) delete storedValues[name];
        },
      },
      session: {
        async get(key) {
          return { [key]: structuredClone(storedValues[key]) };
        },
        async set(values) {
          for (const [key, value] of Object.entries(values)) {
            storedValues[key] = structuredClone(value);
          }
        },
        async remove(key) {
          removed.push(key);
          delete storedValues[key];
        },
      },
    },
    tabs: {
      async query() {
        return [structuredClone(activeTarget)];
      },
    },
    scripting: {
      async executeScript() {
        return [{
          result: activeTarget.url,
          documentId: activeTarget.documentId,
        }];
      },
    },
  };

  const fetch = async (url, init) => {
    fetchCalls.push({ url, init });
    if (fetchHandler) return fetchHandler(url, init);
    return {
      ok: true,
      status: 200,
      json: async () => structuredClone(health),
      text: async () => JSON.stringify(health || {}),
    };
  };

  const context = vm.createContext({
    AbortController,
    chrome,
    console,
    crypto,
    DOMException,
    fetch,
    TextEncoder,
    setTimeout,
    clearTimeout,
    URL,
  });
  vm.runInContext(backgroundSource, context, {
    filename: "extension/background.js",
  });

  return {
    activeTarget,
    fetchCalls,
    hooks: vm.runInContext("({ importAddress, pair, status, validateResolvedMediaURL })", context),
    removed,
    pendingImports() {
      return structuredClone(storedValues.pendingImports || {});
    },
    storedHandoff() {
      return structuredClone(storedValues.handoff || null);
    },
  };
}

function jsonResponse(body, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => structuredClone(body),
    text: async () => JSON.stringify(body),
  };
}

async function importKey(token, url) {
  const input = new TextEncoder().encode(`${token}\0${url}`);
  const digest = await crypto.subtle.digest("SHA-256", input);
  return [...new Uint8Array(digest)].map(value => value.toString(16).padStart(2, "0")).join("");
}

test("validateResolvedMediaURL rejects non-public media addresses", () => {
  const { hooks } = createBackgroundHarness();
  const rejected = [
    "http://127.0.0.1:8080/a.m3u8",
    "http://localhost/a.m3u8",
    "http://[::1]/a.m3u8",
    "http://169.254.169.254/a.m3u8",
    "http://10.0.0.1/a.m3u8",
    "http://2130706433/a.m3u8",
    "https://user:pass@cdn.example/a.m3u8",
    "https://cdn.example/page.html",
  ];

  for (const address of rejected) {
    assert.equal(
      hooks.validateResolvedMediaURL(address),
      null,
      `${address} must be rejected`,
    );
  }
});

test("validateResolvedMediaURL accepts a public HLS playlist", () => {
  const { hooks } = createBackgroundHarness();
  const address = "https://cdn.example/live/channel.m3u8";

  const accepted = hooks.validateResolvedMediaURL(address);

  assert.ok(accepted);
  assert.equal(accepted.href, address);
});

test("status reports that a restarted desktop needs pairing again", async () => {
  const handoff = {
    address: "http://127.0.0.1:8731",
    token: "test-token",
  };
  const harness = createBackgroundHarness({
    handoff,
    health: { app: "muxshift", paired: false },
  });

  const result = await harness.hooks.status();

  assert.equal(result.paired, false);
  assert.equal(result.reachable, true);
  assert.equal(result.restarted, true);
  assert.equal(
    result.reason,
    "the desktop restarted; pair again with a new code",
  );
  assert.equal(harness.fetchCalls.length, 1);
  assert.equal(harness.fetchCalls[0].url, "http://127.0.0.1:8731/health");
  assert.equal(
    harness.fetchCalls[0].init.headers["X-MuxShift-Handoff"],
    "test-token",
  );
  assert.deepEqual(harness.removed, ["handoff", "pendingImports"]);
  assert.equal(harness.storedHandoff(), null);
});

test("status reports that a legacy desktop cannot confirm pairing", async () => {
  const handoff = { address: "http://127.0.0.1:8731", token: "test-token" };
  const harness = createBackgroundHarness({ handoff, health: { app: "muxshift" } });

  const result = await harness.hooks.status();

  assert.equal(result.paired, false);
  assert.equal(result.reachable, true);
  assert.equal(result.unsupported, true);
  assert.deepEqual(harness.storedHandoff(), handoff);
});

test("an unconfirmed import reuses its request id until confirmation", async () => {
  let importCalls = 0;
  const harness = createBackgroundHarness({
    handoff: {
      address: "http://127.0.0.1:8731",
      token: "test-token",
    },
    fetchHandler(url) {
      assert.equal(url, "http://127.0.0.1:8731/import");
      importCalls += 1;
      if (importCalls === 1) {
        throw new DOMException("The request timed out.", "TimeoutError");
      }
      return jsonResponse({ message: "accepted" });
    },
  });
  const address = "https://cdn.example/live/channel.m3u8";

  const first = await harness.hooks.importAddress(address, harness.activeTarget);
  assert.equal(first.failure, "unconfirmed");
  assert.equal(importCalls, 1);
  const firstID = JSON.parse(harness.fetchCalls[0].init.body).requestId;
  assert.match(firstID, /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i);
  assert.equal(firstID.length, 36);
  assert.equal(Object.keys(harness.pendingImports()).length, 1);
  const [storedKey] = Object.keys(harness.pendingImports());
  assert.match(storedKey, /^[0-9a-f]{64}$/);
  assert.deepEqual(Object.keys(harness.pendingImports()[storedKey]).sort(), ["createdAt", "requestId"]);

  const retry = await harness.hooks.importAddress(address, harness.activeTarget);
  assert.equal(retry.ok, true);
  assert.equal(importCalls, 2);
  assert.equal(JSON.parse(harness.fetchCalls[1].init.body).requestId, firstID);
  assert.deepEqual(harness.pendingImports(), {});

  const next = await harness.hooks.importAddress(address, harness.activeTarget);
  assert.equal(next.ok, true);
  assert.notEqual(JSON.parse(harness.fetchCalls[2].init.body).requestId, firstID);
});

test("request ids are scoped to the token, address, and two-minute window", async () => {
  const now = Date.now();
  const address = "https://cdn.example/live/channel.m3u8";
  const otherAddress = "https://cdn.example/live/alternate.m3u8";
  const expiredKey = await importKey("current-token", address);
  const otherTokenKey = await importKey("old-token", address);
  const otherAddressKey = await importKey("current-token", otherAddress);
  const expiredID = crypto.randomUUID();
  const otherTokenID = crypto.randomUUID();
  const otherAddressID = crypto.randomUUID();
  const harness = createBackgroundHarness({
    handoff: {
      address: "http://127.0.0.1:8731",
      token: "current-token",
    },
    pendingImports: {
      [expiredKey]: { requestId: expiredID, createdAt: now - (2 * 60 * 1000) - 1 },
      [otherTokenKey]: { requestId: otherTokenID, createdAt: now },
      [otherAddressKey]: { requestId: otherAddressID, createdAt: now },
    },
    fetchHandler() {
      return jsonResponse({ message: "accepted" });
    },
  });

  const result = await harness.hooks.importAddress(address, harness.activeTarget);

  assert.equal(result.ok, true);
  const requestID = JSON.parse(harness.fetchCalls[0].init.body).requestId;
  assert.notEqual(requestID, expiredID);
  assert.notEqual(requestID, otherTokenID);
  assert.notEqual(requestID, otherAddressID);
  assert.deepEqual(Object.values(harness.pendingImports()).map(entry => entry.requestId), [otherTokenID, otherAddressID]);
});

test("a rejected import forgets its request id", async () => {
  const requestId = crypto.randomUUID();
  const key = await importKey("test-token", "https://cdn.example/live/channel.m3u8");
  const harness = createBackgroundHarness({
    handoff: {
      address: "http://127.0.0.1:8731",
      token: "test-token",
    },
    pendingImports: {
      [key]: { requestId, createdAt: Date.now() },
      ["another-digest"]: { requestId: crypto.randomUUID(), createdAt: Date.now() },
    },
    fetchHandler() {
      return jsonResponse({ reason: "the address was rejected" }, 400);
    },
  });

  const result = await harness.hooks.importAddress(
    "https://cdn.example/live/channel.m3u8",
    harness.activeTarget,
  );

  assert.equal(result.failure, "rejected");
  assert.equal(JSON.parse(harness.fetchCalls[0].init.body).requestId, requestId);
  assert.deepEqual(Object.keys(harness.pendingImports()), ["another-digest"]);
});

test("an expired pairing cleanup cannot delete a concurrent pairing", async () => {
  let harness;
  let pairStart;
  const pairing = new Promise(resolve => {
    pairStart = resolve;
  });
  let started = false;
  harness = createBackgroundHarness({
    handoff: {
      address: "http://127.0.0.1:8731",
      token: "old-token",
    },
    fetchHandler(url) {
      if (url.endsWith("/health")) {
        return jsonResponse({ app: "muxshift", paired: false });
      }
      return jsonResponse({ token: "new-token", address: "http://127.0.0.1:8731" });
    },
    beforeRemove() {
      if (started) return;
      started = true;
      pairStart();
    },
  });

  const status = harness.hooks.status();
  await pairing;
  const pair = harness.hooks.pair("123456");
  const [statusResult, pairResult] = await Promise.all([status, pair]);

  assert.equal(statusResult.restarted, true);
  assert.equal(pairResult.ok, true);
  assert.equal(harness.storedHandoff().token, "new-token");
});
