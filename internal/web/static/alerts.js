// Turns messages on in this browser. Without this file the settings say that it needs JavaScript.
"use strict";

const box = document.querySelector("[data-alerts]");
const say = (text) => {
  const p = box.querySelector("[data-alerts-say]");
  p.textContent = text;
  p.hidden = !text;
};
const send = async (address, values) => {
  // After the session has ended the answer is a redirect to the sign-in.
  const r = await fetch(address, { method: "POST", body: new URLSearchParams(values), redirect: "error" }).catch(() => {
    throw new Error("The server did not answer as expected. Reload the page and try again.");
  });
  const text = await r.text();
  if (!r.ok) throw new Error(r.status === 422 ? text.trim() : "The server did not take it. Try again.");
  return text;
};
const base64 = (buffer) => btoa(String.fromCharCode(...new Uint8Array(buffer))).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
const bytes = (text) => Uint8Array.from(atob(text.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.charCodeAt(0));

async function turnOn() {
  // First of all, because browsers ask only as the direct answer to a click.
  if ((await Notification.requestPermission()) !== "granted") {
    return say("This browser does not allow messages from vitalsink. Allow notifications for this page in the settings of the browser, then try again.");
  }
  say("One moment. The first time can take up to a minute.");
  const key = await send("/settings/alerts/key", {});
  const worker = await navigator.serviceWorker.register("/worker.js");
  await navigator.serviceWorker.ready;
  // One made for another person or an earlier key cannot be used.
  const old = await worker.pushManager.getSubscription();
  if (old && base64(old.options.applicationServerKey) !== key) await old.unsubscribe();
  const s = await worker.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(key) });
  await send("/settings/alerts/devices", { endpoint: s.endpoint, key: base64(s.getKey("p256dh")), auth: base64(s.getKey("auth")) });
  location.assign("/settings?done=alert-device#alerts");
}

// The browser finds itself in the list by the hash of its address.
async function find() {
  const worker = await navigator.serviceWorker.getRegistration("/");
  const s = await worker?.pushManager.getSubscription();
  if (!s) return false;
  const hash = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(s.endpoint));
  const hex = [...new Uint8Array(hash)].map((b) => b.toString(16).padStart(2, "0")).join("");
  const row = box.querySelector(`[data-browser="${hex}"]`);
  if (row) row.querySelector("[data-this]").hidden = false;
  return !!row;
}

if (box) {
  const phone = /iPhone|iPad/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  const button = box.querySelector("[data-alerts-on]");
  if (!window.isSecureContext) {
    // The page says so itself.
  } else if (!("serviceWorker" in navigator && "PushManager" in window && "Notification" in window)) {
    say(phone ? "On an iPhone or iPad, put vitalsink on the home screen first, open it from there and come back to this page." : "This browser cannot show messages.");
  } else {
    find()
      .catch(() => false)
      .then((on) => (button.hidden = on));
    button.addEventListener("click", async () => {
      say("");
      button.setAttribute("aria-busy", "true");
      try {
        await turnOn();
      } catch (e) {
        say(e instanceof Error && e.name === "Error" ? e.message : "This browser could not turn messages on. Its message service may be blocked or not reachable.");
      }
      button.removeAttribute("aria-busy");
    });
  }
}
