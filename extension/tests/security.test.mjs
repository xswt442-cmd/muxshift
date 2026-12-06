import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import vm from "node:vm";

const backgroundSource = await readFile(
  new URL("../background.js", import.meta.url),
  "utf8",
);

function createBackgroundHarness({ health, handoff = null } = {}) {
  let storedHandoff = handoff ? structuredClone(handoff) : null;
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
          return { [key]: structuredClone(storedHandoff) };
        },
        async set(values) {
          if (values.handoff) storedHandoff = structuredClone(values.handoff);
        },
        async remove(key) {
          removed.push(key);
          if (key === "handoff") storedHandoff = null;
        },
      },
    },
  };

  const fetch = async (url, init) => {
    fetchCalls.push({ url, init });
    return {
      ok: true,
      status: 200,
      json: async () => structuredClone(health),
    };
  };

  const context = vm.createContext({
    AbortController,
    chrome,
    console,
    DOMException,
    fetch,
    setTimeout,
    clearTimeout,
    URL,
  });
  vm.runInContext(backgroundSource, context, {
    filename: "extension/background.js",
  });

  return {
    fetchCalls,
    hooks: vm.runInContext("({ status, validateResolvedMediaURL })", context),
    removed,
    storedHandoff() {
      return storedHandoff;
    },
  };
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
  assert.deepEqual(harness.removed, ["handoff"]);
  assert.equal(harness.storedHandoff(), null);
});
