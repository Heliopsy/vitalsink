// Makes the picture anew with each choice, and hands it to the share sheet of the phone.
// Without this file, two buttons show the changes and download the picture.
"use strict";

const form = document.querySelector(".sharing");
const image = document.getElementById("preview");
const share = document.getElementById("share");
const download = document.getElementById("download");
const message = document.getElementById("message");
const pack = (data) => new File([data], download.dataset.file, { type: "image/png" });
// Browsers share files only over HTTPS.
const able = !!navigator.canShare?.({ files: [pack("")] });
let file, running;

const query = () => new URLSearchParams(new FormData(form)).toString();

const asText = (blob) => new Promise((resolve, reject) => {
  const r = new FileReader();
  r.onload = () => resolve(r.result);
  r.onerror = reject;
  r.readAsDataURL(blob);
});

// The share sheet opens only right after a click, so the file has to be there before.
const load = async (show) => {
  running?.abort();
  const mine = (running = new AbortController());
  file = undefined;
  share.disabled = true;
  try {
    const answer = await fetch(`/share/picture?${query()}`, { signal: mine.signal });
    if (!answer.ok || answer.redirected) throw new Error();
    const blob = await answer.blob();
    const address = await asText(blob);
    if (running !== mine) return;
    if (show) {
      const tall = form.elements.shape.value === "tall";
      image.parentElement.classList.toggle("tall", tall);
      image.height = tall ? 1920 : 1080;
      image.src = address;
      message.textContent = "The picture is up to date.";
    }
    file = pack(blob);
    share.disabled = false;
  } catch {
    if (running === mine) message.textContent = "The picture could not be made. Reload the page and try again.";
  }
  if (running === mine) image.parentElement.removeAttribute("aria-busy");
};

document.getElementById("refresh").hidden = true;
form.addEventListener("change", () => {
  history.replaceState(null, "", `/share?${query()}`);
  image.parentElement.setAttribute("aria-busy", "true");
  load(true);
});
// The page stays during a download, so the button must not look busy for ever.
form.addEventListener("submit", () => setTimeout(() => download.removeAttribute("aria-busy"), 1500));

if (able) {
  share.hidden = false;
  download.classList.add("quiet");
  share.addEventListener("click", async () => {
    if (!file) return;
    try {
      await navigator.share({ files: [file] });
    } catch (e) {
      if (e.name !== "AbortError") message.textContent = "Sharing did not work here. Download the picture instead.";
    }
  });
  load(false);
}
