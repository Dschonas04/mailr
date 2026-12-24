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
const VORLIEBEN = { rueckruf: "8", konfetti: "1" };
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
