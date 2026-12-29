// Pages work without this file. It only adds comfort.
"use strict";

// Ask before a form that says it needs it: <form data-confirm="...">.
document.addEventListener("submit", (e) => {
  const text = e.target.dataset.confirm;
  if (text && !window.confirm(text)) e.preventDefault();
  // The page stays during a download. A second click would cancel the first one.
  else if ("download" in e.target.dataset) {
    const b = e.submitter;
    if (b?.hasAttribute("aria-busy")) return e.preventDefault();
    b?.setAttribute("aria-busy", "true");
    setTimeout(() => b?.removeAttribute("aria-busy"), 3000);
  }
  // Checking a password or a key takes a moment, so the button shows that something happens.
  else e.submitter?.setAttribute("aria-busy", "true");
});
addEventListener("pageshow", () => {
  for (const b of document.querySelectorAll("button[aria-busy]")) b.removeAttribute("aria-busy");
});

// A new person most likely lives where this browser is.
for (const s of document.querySelectorAll("select[data-browser-zone]")) {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if ([...s.options].some((o) => o.value === zone)) s.value = zone;
}

// The menu of the person and the dates of a period close like any other menu.
document.addEventListener("click", (e) => {
  for (const m of document.querySelectorAll("details:is(.menu, .own)[open]")) if (!m.contains(e.target)) m.open = false;
});
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  for (const m of document.querySelectorAll("details:is(.menu, .own)[open]")) {
    m.open = false;
    m.querySelector("summary").focus();
  }
});

// A code or password can be copied. Browsers allow that only over HTTPS and on this machine.
if (navigator.clipboard) {
  for (const e of document.querySelectorAll("[data-copy]")) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "quiet copy";
    b.textContent = "Copy";
    const text = e.textContent;
    b.addEventListener("click", async () => {
      try {
        await navigator.clipboard.writeText(text);
        b.textContent = "Copied";
      } catch {
        b.textContent = "Mark and copy it by hand";
      }
    });
    // Inside a list of terms only the parent may hold a button.
    e.tagName === "DD" ? e.append(document.createElement("br"), b) : e.after(b);
  }
}

// The table of contents shows which chapter is being read.
const chapters = [...document.querySelectorAll(".contents a")].map((a) => [a, document.querySelector(a.hash)]);
if (chapters.length) {
  const mark = () => {
    // The last ones can be too short to ever reach the top. Then the one that was asked for counts.
    const end = innerHeight + scrollY >= document.documentElement.scrollHeight - 2;
    const last = chapters.find(([a, h]) => a.hash === location.hash && h.getBoundingClientRect().top > 0) || chapters.at(-1);
    const read = chapters.filter(([, h]) => h.getBoundingClientRect().top < innerHeight / 3);
    const [now] = (end && scrollY > 0 && last) || read.at(-1) || chapters[0];
    for (const [a] of chapters) {
      if (a === now) a.setAttribute("aria-current", "true");
      else a.removeAttribute("aria-current");
    }
  };
  addEventListener("scroll", mark, { passive: true });
  addEventListener("resize", mark);
  addEventListener("hashchange", mark);
  mark();
}

// Installing as an app. Chrome and its relatives offer it to the page, for others the settings
// have the steps. Nothing about it is shown inside the installed app.
if (matchMedia("(display-mode: standalone)").matches || navigator.standalone) {
  for (const e of document.querySelectorAll("[data-install]")) e.hidden = true;
  for (const e of document.querySelectorAll("[data-installed]")) e.hidden = false;
}
let offer;
const offered = () => {
  for (const b of document.querySelectorAll("button[data-install-now]")) b.hidden = !offer;
};
addEventListener("beforeinstallprompt", (e) => {
  e.preventDefault();
  offer = e;
  offered();
});
addEventListener("appinstalled", () => {
  offer = undefined;
  offered();
});
for (const b of document.querySelectorAll("[data-install-now]")) {
  b.addEventListener("click", async (e) => {
    if (!offer) return; // a link then leads to the steps
    e.preventDefault();
    const o = offer; // works only once
    offer = undefined;
    o.prompt();
    await o.userChoice;
    offered();
  });
}
