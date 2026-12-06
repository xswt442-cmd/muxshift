import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import vm from "node:vm";

const appSource = await readFile(new URL("./app.js", import.meta.url), "utf8");

function createClassList() {
  const names = new Set();
  return {
    add(...values) {
      for (const value of values) names.add(value);
    },
    remove(...values) {
      for (const value of values) names.delete(value);
    },
    toggle(value, force) {
      if (force === true) {
        names.add(value);
        return true;
      }
      if (force === false) {
        names.delete(value);
        return false;
      }
      if (names.has(value)) {
        names.delete(value);
        return false;
      }
      names.add(value);
      return true;
    },
  };
}

class BrowserElement {
  constructor(tagName = "div", id = "") {
    this.tagName = tagName.toUpperCase();
    this.id = id;
    this.children = [];
    this.dataset = {};
    this.style = {};
    this.classList = createClassList();
    this.hidden = false;
    this.disabled = false;
    this.value = "";
    this.className = "";
    this.listeners = new Map();
    this.parent = null;
    this.readyState = 0;
    this.currentTime = 0;
    this.duration = NaN;
    this.videoWidth = 0;
    this.paused = true;
    this.ended = false;
    this.error = null;
    this.buffered = { length: 0 };
  }

  get lastChild() {
    return this.children.at(-1) || null;
  }

  append(...nodes) {
    for (const node of nodes) {
      node.parent = this;
      this.children.push(node);
    }
  }

  prepend(...nodes) {
    for (const node of nodes) {
      node.parent = this;
      this.children.unshift(node);
    }
  }

  remove() {
    if (!this.parent) return;
    const index = this.parent.children.indexOf(this);
    if (index >= 0) this.parent.children.splice(index, 1);
    this.parent = null;
  }

  addEventListener(type, listener) {
    const listeners = this.listeners.get(type) || [];
    listeners.push(listener);
    this.listeners.set(type, listeners);
  }

  dispatchEvent(event) {
    const listeners = this.listeners.get(event.type) || [];
    for (const listener of listeners) listener(event);
    return true;
  }

  click() {
    return this.dispatchEvent({ type: "click", target: this });
  }

  setAttribute(name, value) {
    this[name] = value;
  }

  removeAttribute(name) {
    delete this[name];
  }

  getBoundingClientRect() {
    return { left: 0, top: 0, width: 640, height: 360 };
  }

  getContext() {
    return null;
  }

  canPlayType() {
    return "";
  }

  play() {
    this.paused = false;
    return Promise.resolve();
  }

  pause() {
    this.paused = true;
  }

  load() {}
}

function createHlsClass() {
  class FakeHls {
    static Events = { ERROR: "error", FRAG_BUFFERED: "fragBuffered" };
    static ErrorTypes = {
      NETWORK_ERROR: "networkError",
      MEDIA_ERROR: "mediaError",
    };
    static isSupported() {
      return true;
    }

    constructor() {
      this.errorHandler = null;
      this.startLoadCalls = 0;
    }

    loadSource() {}

    attachMedia() {}

    on(event, handler) {
      if (event === FakeHls.Events.ERROR) {
        this.errorHandler = handler;
      } else {
        assert.equal(event, FakeHls.Events.FRAG_BUFFERED);
        this.bufferedHandler = handler;
      }
    }

    startLoad() {
      this.startLoadCalls += 1;
    }

    recoverMediaError() {}

    destroy() {}
  }
  return FakeHls;
}

function createAppHarness({
  Hls = null,
  sessionResponse,
  sessionResponses = [],
  storage = new Map(),
  url = "http://127.0.0.1:8731/",
} = {}) {
  const elements = new Map();
  const documentListeners = new Map();
  const windowListeners = new Map();
  const timers = [];
  const requests = [];
  const sessionQueue = [...sessionResponses];
  const stored = storage;

  const document = {
    fullscreenElement: null,
    createElement(tagName) {
      return new BrowserElement(tagName);
    },
    getElementById(id) {
      if (!elements.has(id)) elements.set(id, new BrowserElement("div", id));
      return elements.get(id);
    },
    addEventListener(type, listener) {
      const listeners = documentListeners.get(type) || [];
      listeners.push(listener);
      documentListeners.set(type, listeners);
    },
    exitFullscreen() {
      return Promise.resolve();
    },
  };

  const location = new URL(url);
  const window = {
    Hls,
    location,
    history: { replaceState() {} },
    sessionStorage: {
      getItem(key) {
        return stored.get(key) || null;
      },
      setItem(key, value) {
        stored.set(key, value);
      },
    },
    addEventListener(type, listener) {
      const listeners = windowListeners.get(type) || [];
      listeners.push(listener);
      windowListeners.set(type, listeners);
    },
    setTimeout(callback, delay) {
      const timer = { id: timers.length + 1, callback, delay, cleared: false };
      timers.push(timer);
      return timer.id;
    },
    clearTimeout(id) {
      const timer = timers.find((candidate) => candidate.id === id);
      if (timer) timer.cleared = true;
    },
  };

  const fetch = async (input, options = {}) => {
    const requestURL = new URL(input);
    const headers = new Headers(options.headers);
    requests.push({
      method: options.method || "GET",
      path: requestURL.pathname,
      headers,
    });
    let response = sessionResponse;
    if (requestURL.pathname === "/api/session" && sessionQueue.length) {
      response = await sessionQueue.shift();
    }
    if (requestURL.pathname === "/api/scene") {
      response = {
        ...JSON.parse(JSON.stringify(sessionResponse)),
        ...JSON.parse(options.body || "{}"),
      };
    }
    const body = JSON.parse(JSON.stringify(response));
    return {
      ok: true,
      status: 200,
      json: async () => body,
      text: async () => JSON.stringify(body),
    };
  };

  const context = vm.createContext({
    console,
    document,
    fetch,
    Headers,
    navigator: {
      language: "en",
      languages: ["en"],
      userAgent: "node-test",
    },
    URL,
    URLSearchParams,
    window,
  });
  const bootstrap = 'start().catch((error) => log(error.message, "error"));';
  const sourceWithoutBootstrap = appSource.trimEnd();
  assert.ok(sourceWithoutBootstrap.endsWith(bootstrap));
  vm.runInContext(sourceWithoutBootstrap.slice(0, -bootstrap.length), context, { filename: "web/app.js" });

  return {
    hooks: vm.runInContext("({ state, elements: el, players, adoptedScene, attachStream, refreshSession })", context),
    requests,
    stored,
    timers,
  };
}

function source(id, fields = {}) {
  return {
    id,
    url: `https://cdn.example/${id}.mp4`,
    name: id,
    volume: 1,
    muted: true,
    shown: id === "source-1",
    ...fields,
  };
}

function deferred() {
  let resolve;
  const promise = new Promise((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

test("session polling keeps the token in tab storage across reload", async () => {
  const storage = new Map();
  const session = { scene: "scene-1", sources: [source("source-1")] };
  const first = createAppHarness({
    sessionResponse: session,
    storage,
    url: "http://127.0.0.1:8731/?token=page-token",
  });

  await first.hooks.refreshSession(false);

  assert.equal(first.requests[0].headers.get("X-MuxShift-Token"), "page-token");
  assert.equal(storage.get("muxshift.web.token"), "page-token");

  const reloaded = createAppHarness({ sessionResponse: session, storage });
  await reloaded.hooks.refreshSession(false);

  assert.equal(reloaded.requests[0].headers.get("X-MuxShift-Token"), "page-token");
});

test("muting a non-first source survives repeated adoptedScene polling", async () => {
  const sources = [
    source("source-1", { volume: 1, muted: true }),
    source("source-2", { volume: 0.35, muted: true, shown: false }),
  ];
  const initial = { scene: "scene-initial", sources };
  const sessions = [1, 2, 3, 4].map((index) => ({
    scene: `scene-${index}`,
    sources: sources.map((item) => ({
      ...item,
      shown: index % 2 === 0 ? item.id === "source-2" : item.id === "source-1",
    })),
  }));
  const { hooks, requests } = createAppHarness({ sessionResponse: initial, sessionResponses: sessions });

  hooks.state.session = initial;
  hooks.state.heard = "source-2";
  hooks.state.volume = 0.35;
  hooks.state.muted = true;

  for (let elapsed = 0; elapsed < 2000; elapsed += 500) {
    await hooks.refreshSession(false);
    assert.equal(requests.filter((request) => request.path === "/api/session").length, elapsed / 500 + 1, `fetch at ${elapsed}ms`);
    assert.equal(hooks.state.heard, "source-2", `poll at ${elapsed}ms`);
    assert.equal(hooks.state.volume, 0.35, `poll at ${elapsed}ms`);
    assert.equal(hooks.state.session.scene, sessions[elapsed / 500].scene, `fresh session at ${elapsed}ms`);
  }
});

test("volume polling leaves an active slider drag untouched", async () => {
  const sources = [
    source("source-1", { volume: 1, muted: true }),
    source("source-2", { volume: 0.75, muted: true, shown: false }),
  ];
  const initial = { scene: "scene-initial", sources };
  const sessions = [1, 2, 3, 4].map((index) => ({
    scene: `scene-${index}`,
    sources: sources.map((item) => ({
      ...item,
      shown: index % 2 === 0 ? item.id === "source-2" : item.id === "source-1",
    })),
  }));
  const { hooks, requests } = createAppHarness({ sessionResponse: initial, sessionResponses: [initial, ...sessions] });

  hooks.state.session = initial;
  hooks.state.heard = "source-2";
  await hooks.refreshSession(false);
  hooks.elements.volume.value = "0.25";
  hooks.elements.volume.dispatchEvent({
    type: "pointerdown",
    target: hooks.elements.volume,
  });
  hooks.elements.volume.dispatchEvent({
    type: "input",
    target: hooks.elements.volume,
  });

  for (let elapsed = 0; elapsed < 2000; elapsed += 500) {
    await hooks.refreshSession(false);
    assert.equal(requests.filter((request) => request.path === "/api/session").length, elapsed / 500 + 2, `fetch at ${elapsed}ms`);
    assert.equal(hooks.state.volume, 0.25, `poll at ${elapsed}ms`);
    assert.equal(hooks.elements.volume.value, "0.25", `slider at ${elapsed}ms`);
    assert.equal(hooks.state.session.scene, sessions[elapsed / 500].scene, `fresh session at ${elapsed}ms`);
  }
});

test("a session poll started before a mute change cannot restore stale state", async () => {
  const sources = [
    source("source-1", { muted: true }),
    source("source-2", { muted: true, shown: false }),
  ];
  const session = { scene: "scene-1", sources };
  const staleSession = JSON.parse(JSON.stringify(session));
  const delayedSession = deferred();
  const { hooks, requests } = createAppHarness({
    sessionResponse: session,
    sessionResponses: [delayedSession.promise],
  });
  hooks.state.session = session;
  hooks.state.heard = "source-1";
  hooks.state.muted = true;
  for (const item of sources) {
    hooks.players.set(item.id, {
      source: item,
      video: new BrowserElement("video"),
      hls: null,
      lastError: "",
      retries: 0,
      retryTimer: null,
    });
  }

  const polling = hooks.refreshSession(false);
  hooks.elements.mute.click();
  assert.equal(hooks.state.muted, false);
  delayedSession.resolve(staleSession);
  await polling;

  assert.equal(hooks.state.muted, false);
  assert.equal(requests.filter((request) => request.path === "/api/session").length, 1);
  assert.equal(requests.filter((request) => request.path === "/api/scene").length, 1);
});

test("mute, volume, and peek controls tolerate an empty session", () => {
  const { hooks } = createAppHarness();
  hooks.state.session = null;

  assert.doesNotThrow(() => {
    hooks.elements.mute.click();
    hooks.elements.volume.value = "0.7";
    hooks.elements.volume.dispatchEvent({
      type: "input",
      target: hooks.elements.volume,
    });
    hooks.elements.peekToggle.click();
    hooks.elements.insetClose.click();
  });
});

test("fatal hls.js errors stop scheduling retries at the limit", () => {
  const Hls = createHlsClass();
  const { hooks, timers } = createAppHarness({ Hls });
  const player = {
    source: source("source-1", {
      url: "https://cdn.example/live.m3u8",
      shown: true,
    }),
    video: new BrowserElement("video"),
    hls: null,
    lastError: "",
    retries: 0,
    retryTimer: null,
  };

  hooks.attachStream(player);
  assert.ok(player.hls);

  const networkError = () => {
    player.hls.errorHandler(null, {
      fatal: true,
      type: Hls.ErrorTypes.NETWORK_ERROR,
      details: "network error",
    });
  };

  for (let index = 0; index < 3; index += 1) {
    networkError();
    networkError();
    assert.equal(player.retries, index + 1);
    assert.equal(timers.length, index + 1);
    assert.ok(!timers[index].cleared);
    timers[index].callback();
  }
  networkError();

  assert.equal(player.retries, 3);
  assert.deepEqual(
    timers.map((timer) => timer.delay),
    [500, 1000, 2000],
  );
  assert.match(player.lastError, /retry limit reached/);

  assert.equal(player.hls.startLoadCalls, 3);

  player.hls.errorHandler(null, {
    fatal: true,
    type: Hls.ErrorTypes.NETWORK_ERROR,
    details: "network error after the limit",
  });
  assert.equal(timers.length, 3);
  assert.match(player.lastError, /retry limit reached/);

  player.hls.bufferedHandler();
  assert.equal(player.retries, 0);
  assert.equal(player.lastError, "");
  networkError();
  assert.equal(timers.length, 4);
  assert.equal(timers[3].delay, 500);
});

test("seek pointercancel resets dragging state and unsupported local HLS logs error", () => {
  const { hooks } = createAppHarness({
    Hls: { isSupported: () => false },
  });

  hooks.elements.seek.dispatchEvent({ type: "pointerdown" });
  assert.equal(hooks.state.dragging, true);
  hooks.elements.seek.dispatchEvent({ type: "pointercancel" });
  assert.equal(hooks.state.dragging, false);

  const player = {
    source: source("source-1", {
      url: "http://127.0.0.1:8731/media/live.m3u8",
      shown: true,
    }),
    video: new BrowserElement("video"),
    hls: null,
    lastError: "",
    retries: 0,
    retryTimer: null,
  };
  hooks.attachStream(player);
  assert.equal(
    player.lastError,
    "local HLS playback requires Media Source Extensions because native requests cannot carry its token",
  );
  assert.equal(hooks.elements.log.children[0].className, "error");
});

test("remote HLS uses native playback when MSE is unavailable", () => {
  const { hooks } = createAppHarness();
  const player = {
    source: source("source-1", {
      url: "https://cdn.example/live.m3u8",
      shown: true,
    }),
    video: new BrowserElement("video"),
    hls: null,
    lastError: "",
    retries: 0,
    retryTimer: null,
  };
  player.video.canPlayType = () => "probably";

  hooks.attachStream(player);

  assert.equal(player.video.src, "https://cdn.example/live.m3u8");
  assert.equal(player.lastError, "");
});
