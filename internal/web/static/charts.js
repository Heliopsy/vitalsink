// Shows the values of a chart where the finger, the pointer or the keyboard is. They come from
// the table below the chart, so nothing is only in this file.
"use strict";

for (const plot of document.querySelectorAll(".plot")) {
  const slots = Number(plot.dataset.slots);
  const card = plot.closest(".chart");
  const keys = [...card.querySelectorAll("thead th")].slice(1);
  const rows = [];
  for (const r of card.querySelectorAll("tbody tr")) rows[Number(r.dataset.slot)] = r;
  const line = card.matches(".k-line, .k-dots");
  let at = -1, tip, cursor;

  const element = (name, className, text) => {
    const e = document.createElement(name);
    e.className = className;
    if (text) e.textContent = text;
    return e;
  };

  const hide = () => {
    tip?.remove();
    cursor?.remove();
    tip = cursor = undefined;
  };

  const show = (slot) => {
    at = Math.max(0, Math.min(slots - 1, slot));
    const row = rows[at];
    if (!row) return;
    if (!tip) {
      tip = element("div", "tip");
      cursor = element("div", "cursor");
      plot.append(cursor, tip);
    }
    const day = row.querySelector("th").firstChild.textContent.trim();
    const note = row.querySelector(".about-day")?.textContent;
    const cells = [...row.querySelectorAll("td")];
    const words = [];
    tip.replaceChildren(element("p", "", day));
    cells.forEach((cell, i) => {
      const entry = element("div", "");
      const name = cell.colSpan > 1 || cells.length < keys.length ? "" : keys[i].textContent;
      if (keys.length > 1 && name) entry.append(element("span", "key " + (keys[i].dataset.key ?? "hidden")));
      entry.append(element("strong", "", cell.textContent));
      if (keys.length > 1 && name) entry.append(element("span", "", name));
      words.push((name + " " + cell.textContent).trim());
      tip.append(entry);
    });
    if (note) {
      tip.append(element("p", "about-day", note));
      words.push(note);
    }
    const width = plot.clientWidth, middle = ((at + 0.5) / slots) * width;
    cursor.style.left = (line ? middle : (at / slots) * width) + "px";
    cursor.style.width = line ? "0" : width / slots + "px";
    // Beside the finger, on the side with more room.
    const side = middle > width / 2 ? middle - tip.offsetWidth - 14 : middle + 14;
    tip.style.left = Math.max(0, Math.min(width - tip.offsetWidth, side)) + "px";
    if (plot === document.activeElement) {
      plot.setAttribute("aria-valuenow", at + 1);
      plot.setAttribute("aria-valuetext", day + ": " + words.join(", "));
    }
  };

  const move = (e) => {
    const box = plot.getBoundingClientRect();
    show(Math.floor(((e.clientX - box.left) / box.width) * slots));
  };
  plot.addEventListener("pointermove", move);
  plot.addEventListener("pointerdown", move);
  plot.addEventListener("pointerleave", (e) => e.pointerType === "mouse" && hide());
  // After a touch the values stay until the next touch elsewhere.
  document.addEventListener("pointerdown", (e) => plot.contains(e.target) || hide());

  // A slider is the widget that screen readers know for "one of many values by arrow key".
  plot.tabIndex = 0;
  plot.setAttribute("role", "slider");
  plot.setAttribute("aria-label", plot.dataset.label + ", values");
  plot.setAttribute("aria-valuemin", 1);
  plot.setAttribute("aria-valuemax", slots);
  plot.setAttribute("aria-valuenow", slots);
  plot.setAttribute("aria-valuetext", "Use the arrow keys");
  plot.addEventListener("focus", () => plot.matches(":focus-visible") && show(at < 0 ? slots - 1 : at));
  plot.addEventListener("blur", hide);
  plot.addEventListener("keydown", (e) => {
    const page = Math.max(2, Math.round(slots / 10));
    const to = { ArrowLeft: at - 1, ArrowDown: at - 1, ArrowRight: at + 1, ArrowUp: at + 1, PageDown: at - page, PageUp: at + page, Home: 0, End: slots - 1 }[e.key];
    if (e.key === "Escape") hide();
    if (to === undefined) return;
    e.preventDefault();
    show(to);
  });
}

// The calendar is one stop for the Tab key, and arrows go from day to day like in any other
// calendar. The line below it says what the day under the pointer or the focus was.
for (const calendar of document.querySelectorAll(".calendar")) {
  const days = [...calendar.querySelectorAll("a")];
  const about = calendar.parentElement.querySelector(".about");
  const hint = about.textContent;
  about.setAttribute("aria-hidden", "true"); // the link itself has the same words
  days.forEach((d, i) => { d.tabIndex = i === days.length - 1 ? 0 : -1; });
  const say = (e) => {
    const day = e.target.closest?.("a");
    about.textContent = day ? day.getAttribute("aria-label") : hint;
  };
  calendar.addEventListener("pointerover", say);
  calendar.addEventListener("focusin", (e) => {
    for (const d of days) d.tabIndex = d === e.target ? 0 : -1;
    say(e);
  });
  calendar.addEventListener("pointerleave", () => { about.textContent = hint; });
  calendar.addEventListener("keydown", (e) => {
    const at = days.indexOf(e.target);
    const to = { ArrowLeft: at - 1, ArrowRight: at + 1, ArrowUp: at - 7, ArrowDown: at + 7, Home: 0, End: days.length - 1 }[e.key];
    if (at < 0 || to === undefined) return;
    e.preventDefault();
    days[Math.max(0, Math.min(days.length - 1, to))].focus();
  });
}
