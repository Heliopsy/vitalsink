// The pages that connect something work without this file. It copies commands and shows by
// itself when a device has arrived.
"use strict";

for (const e of document.querySelectorAll("[data-clip]")) {
  const text = e.textContent;
  const b = document.createElement("button");
  b.type = "button";
  b.className = "quiet clip";
  b.textContent = "Copy";
  b.addEventListener("click", async () => {
    try {
      // Missing without HTTPS. Then the text is at least marked.
      await navigator.clipboard.writeText(text);
      b.textContent = "Copied";
    } catch {
      getSelection().selectAllChildren(e);
      b.textContent = "Marked, now copy it";
    }
    setTimeout(() => { b.textContent = "Copy"; }, 4000);
  });
  // A command has it in the line above, a code below.
  e.tagName === "PRE" ? e.before(b) : e.after(b);
}

// Asks every 5 seconds while somebody looks, for as long as a code is valid.
for (const box of document.querySelectorAll("[data-watch]")) {
  const step = () => box.querySelector("[data-arrival]")?.dataset.arrival;
  const start = step();
  const end = Date.now() + 25 * 60 * 1000;
  const done = () => step() === "arrived" || step() === "none" || Date.now() > end;
  const timer = setInterval(async () => {
    if (document.hidden) return;
    if (done()) return clearInterval(timer);
    try {
      const r = await fetch(box.dataset.watch);
      if (!r.ok || r.redirected) return clearInterval(timer); // signed out
      const next = new DOMParser().parseFromString(await r.text(), "text/html").querySelector("[data-arrival]");
      if (!next || next.dataset.arrival === step()) return;
      // The page of its own also has other help for each state.
      if (location.pathname.startsWith("/devices/check")) return location.reload();
      box.replaceChildren(next);
      if (next.dataset.arrival === "arrived") box.insertAdjacentHTML("beforeend", '<p><a class="button" href="/">See your data</a></p>');
    } catch { /* the server is away for a moment */ }
  }, 5000);
  if (start === "arrived" || start === "none") clearInterval(timer);
}
