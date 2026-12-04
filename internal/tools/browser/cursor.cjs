const fs = require("node:fs");
const path = require("node:path");
const setting = path.join(__dirname, "cursor-enabled");
let enabled = fs.existsSync(setting);
const refreshPages = new Set();
fs.watchFile(setting, { interval: 100, persistent: false }, () => {
  const next = fs.existsSync(setting);
  if (next === enabled) return;
  enabled = next;
  for (const refresh of refreshPages) refresh();
});

function installCursor() {
  const installed = Symbol.for("gektor.browserCursor");
  if (globalThis[installed]) return;
  globalThis[installed] = true;
  for (const type of ["pointermove", "pointerdown"]) {
    addEventListener(type, event => {
      if (!event.isTrusted || event.pointerType !== "mouse") return;
      void globalThis.gektorReportBrowserCursor({
        x: event.clientX, y: event.clientY, click: type === "pointerdown"
      }).catch(() => {
        // Navigation can discard a report in flight.
      });
    }, true);
  }
}

function renderCursor(point) {
  if (!document.documentElement) return;
  let marker = document.querySelector("gektor-browser-cursor");
  if (!marker) {
    marker = document.createElement("gektor-browser-cursor");
    marker.setAttribute("aria-hidden", "true");
    marker.style.cssText = "position:fixed;inset:0 auto auto 0;z-index:2147483647;pointer-events:none";
    const shadow = marker.attachShadow({ mode: "open" });
    const circle = "position:absolute;box-sizing:border-box;border-radius:50%;pointer-events:none;";
    const tip = document.createElement("span");
    tip.id = "tip";
    tip.style.cssText = "position:absolute;width:25px;height:25px;transform-origin:0 0;" +
      "filter:drop-shadow(0 1px 2px #071400)";
    const shell = document.createElement("span");
    shell.style.cssText = "position:absolute;inset:0;background:#b1ff47;" +
      "clip-path:polygon(0 0, 97% 83%, 31% 68%, 0 94%)";
    const core = document.createElement("span");
    core.style.cssText = "position:absolute;inset:0;background:linear-gradient(145deg,#19380d,#4fbe1b);" +
      "clip-path:polygon(9% 20%, 65% 68%, 29% 60%, 9% 77%)";
    tip.append(shell, core);
    const ring = document.createElement("span");
    ring.id = "ring";
    ring.style.cssText = circle + "inset:-12px auto auto -12px;width:24px;height:24px;" +
      "border:2px solid #b1ff47;opacity:0;box-shadow:0 0 8px #78df31";
    shadow.append(ring, tip);
  }
  marker.style.opacity = globalThis[Symbol.for("gektor.browserCursorHidden")] ? "0" : "";
  const x = Math.max(0, Math.min(point.x, innerWidth - 1));
  const y = Math.max(0, Math.min(point.y, innerHeight - 1));
  marker.style.transform = `translate(${x}px, ${y}px)`;
  if (!marker.isConnected) document.documentElement.append(marker);
  marker.style.transition = "transform 190ms ease-out";
  if (point.click) {
    const tip = marker.shadowRoot.querySelector("#tip");
    for (const animation of tip.getAnimations()) animation.cancel();
    tip.animate([{ transform: "scale(1)" }, { transform: "scale(.78)" },
      { transform: "scale(1)" }], { delay: 150, duration: 180, easing: "ease-out" });
    const ring = marker.shadowRoot.querySelector("#ring");
    for (const animation of ring.getAnimations()) animation.cancel();
    ring.animate([{ opacity: 1, transform: "scale(.6)" },
      { opacity: 0, transform: "scale(2)" }], { delay: 150, duration: 420, easing: "ease-out" });
  }
}

const wrapped = new WeakSet();
const captures = new WeakMap();

function setCursorHidden(page, hidden) {
  // Use CSSOM so strict page CSP does not block screenshot masking.
  return page.evaluate(value => {
    globalThis[Symbol.for("gektor.browserCursorHidden")] = value;
    const marker = document.querySelector("gektor-browser-cursor");
    if (marker) marker.style.opacity = value ? "0" : "";
  }, hidden).catch(() => {
    // A replacement document starts without a marker.
  });
}

function excludeCursorFromScreenshots(owner, pageFor) {
  if (wrapped.has(owner)) return;
  const screenshot = owner.screenshot;
  owner.screenshot = async function (options) {
    const page = pageFor(this);
    let active = captures.get(page);
    if (!active) {
      active = { count: 0, hidden: setCursorHidden(page, true) };
      captures.set(page, active);
    }
    active.count++;

    try {
      await active.hidden;
      return await screenshot.call(this, options);
    } finally {
      if (--active.count === 0) {
        captures.delete(page);
        await setCursorHidden(page, false);
      }
    }
  };
  wrapped.add(owner);
}

exports.default = async ({ page }) => {
  let position;
  let latest = 0;
  // Browser DOM events share isTrusted with real mouse input. Only mirror
  // events delivered during a Playwright pointer action.
  const actions = new Set();
  const pointerMethods = new Set([
    "hover", "click", "dblclick", "dragAndDrop", "check", "uncheck",
    "mouseMove", "mouseClick", "mouseDown"
  ]);
  const listener = {
    onApiCallBegin(zone, call) {
      if (pointerMethods.has(call.method)) actions.add(zone);
    },
    onApiCallEnd(zone) {
      actions.delete(zone);
    }
  };
  page._instrumentation.addListener(listener);
  const refresh = () => {
    if (!enabled) {
      latest++;
      void page.evaluate(() => document.querySelector("gektor-browser-cursor")?.remove()).catch(() => {});
      return;
    }
    if (position) void page.evaluate(renderCursor, position).catch(() => {
      // A newer navigation will redraw the marker.
    });
  };
  refreshPages.add(refresh);
  page.once("close", () => {
    refreshPages.delete(refresh);
    page._instrumentation.removeListener(listener);
  });
  page.on("domcontentloaded", refresh);
  await page.exposeBinding("gektorReportBrowserCursor", async ({ frame }, point) => {
    if (!enabled || !actions.size || !Number.isFinite(point?.x) || !Number.isFinite(point?.y)) return;
    const update = ++latest;
    let { x, y } = point;
    if (frame !== page.mainFrame()) {
      const element = await frame.frameElement();
      try {
        const box = await element.boundingBox();
        if (!box) return;
        const inset = await element.evaluate(el => ({ x: el.clientLeft, y: el.clientTop }));
        x += box.x + inset.x;
        y += box.y + inset.y;
      } finally {
        await element.dispose();
      }
    }
    if (update !== latest) return;
    position = { x, y };
    await page.evaluate(renderCursor, { ...position, click: point.click === true });
  });
  await page.addInitScript(installCursor);
  await Promise.allSettled(page.frames().map(frame => frame.evaluate(installCursor)));
  excludeCursorFromScreenshots(page, target => target);
  // MCP element screenshots use Locators, including for targets inside frames.
  excludeCursorFromScreenshots(Object.getPrototypeOf(page.locator("html")), target => target.page());
};
