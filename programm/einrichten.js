"use strict";
const $ = (id) => document.getElementById(id), form = $("form");
function zeige() { const s = form.modus.value === "server"; $("server").hidden = !s; $("lokal").hidden = s; }
function fehler(t) { $("fehler").textContent = t; $("fehler").hidden = !t; }
form.addEventListener("change", zeige);
form.addEventListener("submit", async (e) => {
  e.preventDefault();
  fehler("");
  try { await window.mailr.speichern({ modus: form.modus.value, adresse: $("adresse").value, kiAdresse: $("kiAdresse").value, kiModell: $("kiModell").value }); } catch (x) {
    fehler(x.message.replace(/^Error invoking remote method '\w+': Error: /, ""));
  }
});
window.mailr.lesen().then((e) => {
  if (e.modus) form.modus.value = e.modus;
  for (const f of ["adresse", "kiAdresse", "kiModell"]) $(f).value = e[f] || "";
  zeige();
});
fehler(new URLSearchParams(location.search).get("fehler") || "");
