"use strict";
// Kleinigkeiten, die beide Seiten brauchen.
const $ = (id) => document.getElementById(id);

// el baut ein Element. Text geht immer durch textContent, nie als HTML:
// Betreff und Absender stammen von Fremden.
function el(tag, eigenschaften, ...kinder) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(eigenschaften || {})) {
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (v === true) e.setAttribute(k, "");
    else if (v !== false && v != null) e.setAttribute(k, v);
  }
  e.append(...kinder.filter((k) => k != null && k !== false));
  return e;
}

function symbol(name) {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("class", "symbol");
  s.setAttribute("aria-hidden", "true");
  const u = document.createElementNS("http://www.w3.org/2000/svg", "use");
  u.setAttribute("href", "/statisch/symbole.svg#" + name);
  s.append(u);
  return s;
}

// Kleine Vorlieben je Browser. Ohne Speicher gilt die Vorgabe.
const VORLIEBEN = { rueckruf: "8", konfetti: "1", erinnern: "10" };
function vorliebe(name, wert) {
  try {
    if (wert !== undefined) localStorage.setItem("mailr." + name, wert);
    return localStorage.getItem("mailr." + name) ?? VORLIEBEN[name];
  } catch (e) { return VORLIEBEN[name]; }
}

async function api(weg, inhalt, methode, abbruch) {
  const o = { method: methode || (inhalt === undefined ? "GET" : "POST"), headers: { "X-Mailr": "1" }, signal: abbruch };
  if (inhalt instanceof FormData) o.body = inhalt;
  else if (inhalt !== undefined) { o.body = JSON.stringify(inhalt); o.headers["Content-Type"] = "application/json"; }
  let r;
  try { r = await fetch("/api/" + weg, o); } catch (e) {
    if (e.name === "AbortError") throw e;
    throw new Error("Mailr ist nicht erreichbar");
  }
  const d = await r.json().catch(() => ({}));
  if (r.status === 401) { location.reload(); }
  if (!r.ok) throw new Error(d.fehler || "Fehler " + r.status);
  return d;
}

// ---------- Kalender ----------
const ZONE = Intl.DateTimeFormat().resolvedOptions().timeZone || "Europe/Berlin";
const uhrzeit = (t) => new Date(t * 1000).toLocaleTimeString("de-DE", { hour: "2-digit", minute: "2-digit" });
// Ganztägiges liegt auf Mitternacht UTC und gilt für den Tag, nicht für den Augenblick.
function alsTag(t, ganztags) {
  const d = new Date(t * 1000);
  return ganztags ? new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()) : d;
}
const tagText = (d) => d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0");
function zeitraum(t) {
  const a = alsTag(t.beginn, t.ganztags), b = alsTag(t.ganztags ? t.ende - 86400 : t.ende, t.ganztags);
  const tag = (d) => d.toLocaleDateString("de-DE", { weekday: "short", day: "numeric", month: "long", year: "numeric" });
  const gleich = a.toDateString() === b.toDateString();
  if (t.ganztags) return gleich ? tag(a) + ", ganztägig" : tag(a) + " bis " + tag(b);
  return tag(a) + ", " + uhrzeit(t.beginn) + (t.ende === t.beginn ? "" : " bis " + (gleich ? "" : tag(b) + ", ") + uhrzeit(t.ende)) + " Uhr";
}
function bisDahin(t) {
  const m = Math.round((t.beginn - Date.now() / 1000) / 60);
  if (t.ganztags || m > 36 * 60) {
    const h = new Date(); h.setHours(0, 0, 0, 0);
    const d = alsTag(t.beginn, t.ganztags); d.setHours(0, 0, 0, 0);
    const n = Math.round((d - h) / 864e5);
    return n <= 0 ? "heute" : n === 1 ? "morgen" : "in " + n + " Tagen";
  }
  return m <= 0 ? "jetzt" : m === 1 ? "in 1 Minute" : m < 90 ? "in " + m + " Minuten" : "in " + Math.round(m / 60) + " Stunden";
}
const holeTermine = (von, bis) => api("termine?" + new URLSearchParams({ von: Math.floor(von / 1000), bis: Math.floor(bis / 1000), zone: ZONE }));

// Erinnert an zugesagte und eigene Termine, solange Mailr offen ist. Offene
// Einladungen erinnern nicht: sonst könnte jeder Fremde hier Meldungen auslösen.
async function erinnere() {
  const vorher = Number(vorliebe("erinnern")) || 0;
  if (!vorher) return;
  let l;
  try { l = (await holeTermine(Date.now(), Date.now() + vorher * 60000 + 1000)).termine; } catch (e) { return; }
  for (const t of l) {
    if (t.ganztags || t.abgesagt || t.antwort === "nein" || (t.einladung && !t.antwort) || t.beginn * 1000 < Date.now()) continue;
    const kennung = "mailr.erinnert." + t.id + "." + t.beginn;
    try { if (localStorage.getItem(kennung)) continue; localStorage.setItem(kennung, "1"); } catch (e) { /* ohne Speicher eben in jedem Fenster */ }
    const text = uhrzeit(t.beginn) + " Uhr" + (t.ort ? ", " + t.ort : "");
    if ("Notification" in window && Notification.permission === "granted") {
      const n = new Notification(t.titel || "Termin", { body: text, tag: kennung });
      n.onclick = () => { window.focus(); location.href = "/kalender"; };
    } else {
      const m = el("div", { class: "meldung erinnerung", role: "alert" }, symbol("bell"), el("span", {}, (t.titel || "Termin") + ": " + bisDahin(t) + ", " + text), el("button", { type: "button", onclick: () => m.remove() }, "OK"));
      document.body.append(m);
    }
  }
  try { // alte Vermerke wegräumen
    for (const k of Object.keys(localStorage)) if (k.startsWith("mailr.erinnert.") && Number(k.split(".").pop()) * 1000 < Date.now() - 864e5) localStorage.removeItem(k);
  } catch (e) { /* egal */ }
}
if (document.querySelector("nav")) { setInterval(erinnere, 60000); setTimeout(erinnere, 1500); }
