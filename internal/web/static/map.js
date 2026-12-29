// Zoom and the timeline of the map. Without this file, all routes are visible at once.
"use strict";

const svg = document.querySelector(".map svg");
if (svg) {
  const ground = svg.parentElement;
  const whole = svg.viewBox.baseVal;
  const [width, height] = [whole.width, whole.height];
  let x = 0, y = 0, w = width;
  const scale = ground.querySelector(".scale");

  // Lines, dots and names keep their size on the screen, whatever the zoom.
  const draw = () => {
    w = Math.min(width, Math.max(width / 60, w));
    const h = (w * height) / width;
    x = Math.min(width - w, Math.max(0, x));
    y = Math.min(height - h, Math.max(0, y));
    svg.setAttribute("viewBox", `${x} ${y} ${w} ${h}`);
    svg.style.setProperty("--dot", w / svg.clientWidth);
    ruler();
  };

  // The server wrote the length for the whole map. Zoomed in, a shorter one fits.
  const text = scale.textContent.split(" ");
  const metric = text[1] === "km" || text[1] === "m";
  const length = Number(scale.dataset.length);
  const amount = Number(text[0].replaceAll(/[^0-9.]/g, "")) * (text[1] === "km" ? 1000 : 1);
  const ruler = () => {
    const most = ((110 * w) / svg.clientWidth / length) * amount;
    const ten = 10 ** Math.floor(Math.log10(most));
    const round = [5, 2, 1].find((n) => n * ten <= most) * ten;
    scale.style.width = `${(round / amount) * length * (svg.clientWidth / w)}px`;
    const short = (n) => String(Number(n.toPrecision(3)));
    scale.textContent = !metric ? `${short(round)} ${text[1]}` : round >= 1000 ? `${short(round / 1000)} km` : `${short(round)} m`;
  };

  const zoom = (by, clientX, clientY) => {
    const box = svg.getBoundingClientRect();
    const fx = clientX === undefined ? 0.5 : (clientX - box.left) / box.width;
    const fy = clientY === undefined ? 0.5 : (clientY - box.top) / box.height;
    const next = Math.min(width, Math.max(width / 60, w * by));
    x += (w - next) * fx;
    y += ((w - next) * fy * height) / width;
    w = next;
    draw();
  };

  const buttons = document.createElement("div");
  buttons.className = "zoom";
  for (const [name, sign, by] of [["Zoom in", "+", 0.6], ["Zoom out", "\u2212", 1 / 0.6], ["Show all", "\u2922", 1000]]) {
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = sign;
    b.setAttribute("aria-label", name);
    b.addEventListener("click", () => zoom(by));
    buttons.append(b);
  }
  ground.append(buttons);

  // Only with Ctrl, or the page would not scroll any more over the map.
  svg.addEventListener("wheel", (e) => {
    if (!e.ctrlKey && !e.metaKey) return;
    e.preventDefault();
    zoom(1.0015 ** e.deltaY, e.clientX, e.clientY);
  }, { passive: false });

  // One finger scrolls the page until the map is zoomed in, two always zoom.
  const fingers = new Map();
  let moved = false;
  const spread = () => {
    const [a, b] = [...fingers.values()];
    return Math.hypot(a.x - b.x, a.y - b.y);
  };
  svg.addEventListener("pointerdown", (e) => {
    if (fingers.size === 0) moved = false;
    fingers.set(e.pointerId, { x: e.clientX, y: e.clientY });
  });
  addEventListener("pointermove", (e) => {
    const last = fingers.get(e.pointerId);
    if (!last) return;
    const now = { x: e.clientX, y: e.clientY };
    if (!moved && Math.hypot(now.x - last.x, now.y - last.y) < 4) return;
    moved = true;
    const before = fingers.size === 2 ? spread() : 0;
    fingers.set(e.pointerId, now);
    if (fingers.size === 2) {
      const [a, b] = [...fingers.values()];
      zoom(before / Math.max(1, spread()), (a.x + b.x) / 2, (a.y + b.y) / 2);
    } else if (fingers.size === 1) {
      x -= ((now.x - last.x) * w) / svg.clientWidth;
      y -= ((now.y - last.y) * w) / svg.clientWidth;
      draw();
    }
    svg.classList.toggle("near", w < width);
  });
  const lift = (e) => fingers.delete(e.pointerId);
  addEventListener("pointerup", lift);
  addEventListener("pointercancel", lift);
  svg.addEventListener("dragstart", (e) => e.preventDefault());
  // The end of a drag is no click on a route.
  svg.addEventListener("click", (e) => { if (moved) e.preventDefault(); }, true);
  buttons.addEventListener("click", () => svg.classList.toggle("near", w < width));
  addEventListener("resize", draw);
  draw();

  const line = document.querySelector(".timeline");
  if (line) {
    const months = JSON.parse(line.dataset.months);
    const [play, range, says] = ["button", "input", "output"].map((n) => line.querySelector(n));
    const routes = [...svg.querySelectorAll("a[data-month]")];
    range.max = months.length - 1;
    range.value = range.max;
    line.hidden = false;
    const show = () => {
      const at = Number(range.value);
      let count = 0;
      for (const r of routes) {
        const month = Number(r.dataset.month);
        r.classList.toggle("later", month > at);
        r.classList.toggle("this", month === at && at < months.length - 1);
        if (month <= at) count++;
      }
      range.setAttribute("aria-valuetext", months[at]);
      svg.dispatchEvent(new Event("month"));
      says.textContent = `${months[at]}: ${count} ${count === 1 ? "route" : "routes"}`;
    };
    let timer = 0;
    const stop = () => {
      clearInterval(timer);
      timer = 0;
      play.textContent = "Play";
    };
    range.addEventListener("input", () => { stop(); show(); });
    play.addEventListener("click", () => {
      if (timer) return stop();
      if (range.value === range.max) range.value = 0;
      show();
      play.textContent = "Pause";
      // The whole story in about ten seconds, but no month too short to see.
      timer = setInterval(() => {
        range.value = Number(range.value) + 1;
        show();
        if (range.value === range.max) stop();
      }, Math.min(700, Math.max(180, 10000 / months.length)));
    });
    show();
  }
}
