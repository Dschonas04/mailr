"use strict";
(function () {
  const TAGE = ["Mo", "Di", "Mi", "Do", "Fr", "Sa", "So"];
  const STAND = { ja: "zugesagt", vielleicht: "mit Vorbehalt", nein: "abgesagt" };
  const STUNDE = 44; // Höhe in der Wochenansicht
  let sicht = "monat", tag = heute(), termine = [], frei = new Map(), konten = [], bearbeitet = null, vonMail = "", geheim = false, lauf = 0;

  function heute() { const d = new Date(); d.setHours(0, 0, 0, 0); return d; }
  const plus = (d, n) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
  const montag = (d) => plus(d, -((d.getDay() + 6) % 7));
  const gleich = (a, b) => a.toDateString() === b.toDateString();
  function kalenderwoche(d) {
    const x = plus(montag(d), 3), erste = new Date(x.getFullYear(), 0, 4); // die Woche mit dem Donnerstag zählt
    return 1 + Math.round((montag(x) - montag(erste)) / 6048e5);
  }
  let uhr;
  function melde(text, schlecht) {
    $("meldung").replaceChildren(el("span", {}, text));
    $("meldung").classList.toggle("schlecht", !!schlecht);
    $("meldung").hidden = false;
    clearTimeout(uhr);
    uhr = setTimeout(() => { $("meldung").hidden = true; }, schlecht ? 9000 : 3500);
  }
  const scheitert = (e) => melde(e.message, true);

  function bereich() {
    if (sicht === "monat") { const a = montag(new Date(tag.getFullYear(), tag.getMonth(), 1)); return [a, plus(a, 42)]; }
    if (sicht === "woche") { const a = montag(tag); return [a, plus(a, 7)]; }
    return [tag, plus(tag, 60)];
  }
  // Liegt der Termin an diesem Tag?
  function am(t, d) {
    const a = alsTag(t.beginn, t.ganztags), b = alsTag(t.ende, t.ganztags);
    return a < plus(d, 1) && (b > d || a >= d);
  }
  const klasse = (t) => "termin" + (t.ganztags ? " ganz" : "") + (t.abgesagt ? " gestrichen" : t.antwort === "nein" ? " nein" : t.einladung && t.antwort !== "ja" ? " offen" : "");
  const knopf = (t, mitZeit) => el("button", { type: "button", class: klasse(t), title: (t.titel || "(ohne Titel)") + "\n" + zeitraum(t), onclick: (e) => { e.stopPropagation(); zeige(t); } },
    mitZeit && !t.ganztags ? el("time", {}, uhrzeit(t.beginn)) : null, t.titel || "(ohne Titel)");

  // ---------- Ansichten ----------
  function monat() {
    const [a] = bereich(), zellen = [];
    for (let i = 0; i < 42; i++) {
      const d = plus(a, i), da = termine.filter((t) => am(t, d)), f = frei.get(tagText(d));
      const platz = da.length > 4 ? 3 : 4;
      zellen.push(el("div", { class: "tag" + (d.getMonth() !== tag.getMonth() ? " fremd" : "") + (gleich(d, new Date()) ? " heute" : "") + (f || d.getDay() === 0 ? " frei" : ""), onclick: () => neu(d) },
        el("div", { class: "nummer" }, i % 7 ? null : el("small", { class: "muted", title: "Kalenderwoche" }, "KW " + kalenderwoche(d)), f ? el("small", { class: "feier", title: f }, f) : null, el("span", {}, String(d.getDate()))),
        ...da.slice(0, platz).map((t) => knopf(t, true)),
        da.length > platz ? el("button", { type: "button", class: "mehr", onclick: (e) => { e.stopPropagation(); gehe("woche", d); } }, "+" + (da.length - platz) + " weitere") : null));
    }
    return el("div", { class: "monat" }, ...TAGE.map((t) => el("div", { class: "wochentag" }, t)), ...zellen);
  }

  function woche() {
    const [a] = bereich(), tage = [...Array(7).keys()].map((i) => plus(a, i));
    const kopf = tage.map((d) => el("div", { class: "wochentag" + (gleich(d, new Date()) ? " heute" : "") }, TAGE[(d.getDay() + 6) % 7] + " ", el("span", {}, String(d.getDate())), el("small", { class: "feier" }, frei.get(tagText(d)) || "")));
    const lang = (t) => t.ganztags || t.ende - t.beginn >= 86400;
    const ganz = tage.map((d) => el("div", { class: "ganztags" }, ...termine.filter((t) => lang(t) && am(t, d)).map((t) => knopf(t))));
    const spalten = tage.map((d) => {
      const s = el("div", { class: "spalte-tag", onclick: (e) => { const m = Math.floor((e.clientY - s.getBoundingClientRect().top) / STUNDE * 2) / 2; neu(d, Math.max(0, Math.min(23.5, m))); } });
      // Gleichzeitiges steht nebeneinander: Gruppen, die sich berühren, teilen sich die Breite.
      const l = termine.filter((t) => !lang(t) && am(t, d)).map((t) => ({ t, a: Math.max(0, (t.beginn * 1000 - d) / 36e5), b: Math.min(24, (t.ende * 1000 - d) / 36e5) }));
      for (const x of l) x.b = Math.max(x.b, x.a + 0.5);
      let gruppe = [], ende = -1;
      const setze = () => {
        const reihen = [];
        for (const x of gruppe) {
          let i = reihen.findIndex((r) => r <= x.a);
          if (i < 0) i = reihen.length;
          reihen[i] = x.b; x.i = i;
        }
        for (const x of gruppe) {
          const k = knopf(x.t, true);
          k.style.top = x.a * STUNDE + "px"; k.style.height = (x.b - x.a) * STUNDE - 2 + "px";
          k.style.left = 100 * x.i / reihen.length + "%"; k.style.width = "calc(" + 100 / reihen.length + "% - 3px)";
          s.append(k);
        }
        gruppe = [];
      };
      for (const x of l) { if (x.a >= ende && gruppe.length) { setze(); ende = -1; } gruppe.push(x); ende = Math.max(ende, x.b); }
      setze();
      if (gleich(d, new Date())) { const j = el("i", { class: "jetzt" }); j.style.top = (Date.now() - d) / 36e5 * STUNDE + "px"; s.append(j); }
      return s;
    });
    const stunden = el("div", { class: "stunden" }, ...[...Array(24).keys()].map((h) => { const s = el("small", {}, h ? h + ":00" : ""); s.style.height = STUNDE + "px"; return s; }));
    return el("div", { class: "woche" }, el("div", { class: "wochenkopf" }, el("div", { class: "muted" }, "KW " + kalenderwoche(a)), ...kopf, el("div"), ...ganz), el("div", { class: "wochenleib" }, stunden, ...spalten));
  }

  function liste() {
    const [a] = bereich(), teile = [];
    for (let i = 0; i < 60; i++) {
      const d = plus(a, i), da = termine.filter((t) => am(t, d)), f = frei.get(tagText(d));
      if (!da.length && !f) continue;
      teile.push(el("section", {}, el("h2", {}, d.toLocaleDateString("de-DE", { weekday: "long", day: "numeric", month: "long" }), f ? el("small", { class: "feier" }, f) : null),
        ...da.map((t) => el("button", { type: "button", class: "listenzeile " + klasse(t), onclick: () => zeige(t) }, el("time", {}, t.ganztags ? "ganztägig" : uhrzeit(t.beginn) + " bis " + uhrzeit(t.ende)), el("span", {}, t.titel || "(ohne Titel)"), el("span", { class: "muted" }, t.ort)))));
    }
    return el("div", { class: "agenda" }, ...(teile.length ? teile : [el("div", { class: "leer" }, el("strong", {}, "Nichts geplant"), "In den nächsten 60 Tagen steht nichts an.")]));
  }

  async function zeichne(still) {
    const nr = ++lauf, [a, b] = bereich();
    for (const k of document.querySelectorAll("[data-sicht]")) { k.classList.toggle("aktiv", k.dataset.sicht === sicht); k.setAttribute("aria-pressed", String(k.dataset.sicht === sicht)); }
    $("kal-titel").textContent = tag.toLocaleDateString("de-DE", { month: "long", year: "numeric" });
    try {
      const d = await holeTermine(a, b);
      if (nr !== lauf) return;
      termine = d.termine; frei = new Map(d.feiertage.map((f) => [f.tag, f.name]));
      const alt = document.querySelector(".woche"), oben = still && alt ? alt.scrollTop : null;
      $("kal").replaceChildren({ monat, woche, liste }[sicht]());
      const w = document.querySelector(".woche");
      if (w) w.scrollTop = oben ?? 7 * STUNDE;
    } catch (e) { scheitert(e); }
    naechster();
  }
  async function naechster() {
    try {
      const l = (await holeTermine(Date.now(), Date.now() + 30 * 864e5)).termine.filter((t) => !t.abgesagt && t.antwort !== "nein" && (t.beginn * 1000 > Date.now() || t.ganztags));
      $("kal-naechster").textContent = l.length ? "Als Nächstes: " + (l[0].titel || "(ohne Titel)") + ", " + bisDahin(l[0]) : "";
    } catch (e) { /* nur Zierde */ }
  }

  function gehe(s, d) {
    const ziel = "#" + s + "/" + tagText(d);
    if (location.hash === ziel) lies(); else location.hash = ziel;
  }
  function schritt(n) { gehe(sicht, sicht === "monat" ? new Date(tag.getFullYear(), tag.getMonth() + n, 1) : plus(tag, n * (sicht === "woche" ? 7 : 30))); }
  function lies() {
    const [weg, rest] = location.hash.slice(1).split(/[/?](.*)/s);
    if (weg === "neu") {
      const p = new URLSearchParams(rest), d = new Date(p.get("tag") + "T00:00");
      history.replaceState(null, "", "/kalender#monat/" + (isNaN(d) ? tagText(heute()) : tagText(d)));
      if (!isNaN(d)) tag = d;
      zeichne();
      const [h, m] = (p.get("zeit") || "").split(":");
      neu(tag, h ? Number(h) + Number(m) / 60 : null, { titel: p.get("titel"), ort: p.get("ort"), mail: p.get("mail"), geheim: p.get("geheim") === "1" });
      return;
    }
    if (["monat", "woche", "liste"].includes(weg)) {
      sicht = weg;
      const d = new Date(rest + "T00:00");
      if (!isNaN(d)) tag = d;
    }
    zeichne();
  }

  // ---------- Ein Termin ----------
  function links(t) {
    return t.split(/(https?:\/\/[^\s<>"]+[^\s<>".,;:!?)\]])/g).map((s, i) => i % 2 ? el("a", { href: s, target: "_blank", rel: "noopener noreferrer" }, s) : s);
  }
  function zeige(t) {
    const d = $("t-blick"), zu = () => d.close(), eigen = t.quelle !== "mail" && !t.einladung;
    const tun = async (f, text) => { try { const x = await f(); zu(); if (x && x.hinweis) melde(x.hinweis, true); else melde(text); zeichne(true); } catch (e) { scheitert(e); zu(); } };
    const gaeste = t.gaeste || [];
    const fuss = [el("button", { type: "button", onclick: zu }, "Schließen")];
    const absagen = t.quelle === "selbst" && gaeste.length ? " Die Gäste bekommen eine Absage." : "";
    if (t.regel && !t.rid) fuss.unshift(el("button", { type: "button", class: "leise gefahr", onclick: () => tun(() => api("termine/" + t.id + "?nur=" + t.beginn, undefined, "DELETE"), "Dieser Tag ist gestrichen") }, "Nur diesen Tag löschen"));
    fuss.unshift(el("button", { type: "button", class: "leise gefahr", onclick: () => { if (confirm((t.regel ? "Die ganze Reihe löschen?" : "Termin löschen?") + absagen)) tun(() => api("termine/" + t.id, undefined, "DELETE"), "Termin gelöscht"); } }, t.regel ? "Reihe löschen" : "Löschen"));
    if (eigen) fuss.push(el("button", { type: "button", class: "primaer", onclick: () => { zu(); bearbeite(t); } }, "Bearbeiten"));
    d.replaceChildren(el("h2", {}, t.titel || "(ohne Titel)"), el("p", {}, zeitraum(t) + (t.regel ? ", wiederholt sich" : "")),
      ...[t.abgesagt ? el("p", { class: "stoerung" }, "Abgesagt") : null,
        t.geheim ? el("p", { class: "muted" }, symbol("lock"), " Aus einer verschlüsselten Mail: Antworten gehen verschlüsselt, Abo und KI-Zugang sehen nur „Beschäftigt“.") : null,
        t.ort ? el("p", {}, symbol("map-pin"), " ", ...links(t.ort)) : null,
        t.notiz ? el("div", { class: "notiz" }, ...links(t.notiz)) : null,
        t.organisator.adresse ? el("p", { class: "muted" }, "Eingeladen von " + (t.organisator.name || t.organisator.adresse)) : null,
        gaeste.length ? el("ul", { class: "gaeste" }, ...gaeste.map((g) => el("li", {}, g.name || g.adresse, el("span", { class: "muted" }, " " + (STAND[g.stand] || "noch offen"))))) : null,
        t.mailNr ? el("p", {}, el("a", { href: "/#mail/" + t.mailNr }, "Mail dazu öffnen")) : null,
        t.einladung && !t.abgesagt ? el("div", { class: "knoepfe" }, ...[["ja", "Zusagen"], ["vielleicht", "Vielleicht"], ["nein", "Absagen"]].map(([a, text]) =>
          el("button", { type: "button", "aria-pressed": String(t.antwort === a), title: "Schickt eine Antwort an " + t.organisator.adresse, onclick: () => tun(() => api("termine/" + t.id + "/antwort", { antwort: a }), "Antwort verschickt") }, text))) : null].filter(Boolean),
      el("div", { class: "knopfgruppe" }, ...fuss));
    d.showModal();
  }

  const zeit = (h) => String(Math.floor(h)).padStart(2, "0") + ":" + String(Math.round(h % 1 * 60)).padStart(2, "0");
  function form(titel) {
    $("t-form").reset(); $("t-mehr").open = false; $("t-fehler").hidden = true;
    $("t-ueber").textContent = titel;
    for (const o of $("t-regel").querySelectorAll("[data-eigen]")) o.remove();
    $("t-einladen").hidden = !konten.length;
  }
  function zeiten() { const g = $("t-ganztags").checked; for (const i of ["t-vonzeit", "t-biszeit"]) { $(i).hidden = g; $(i).required = !g; } }
  function neu(d, stunde, mehr) {
    form("Neuer Termin");
    bearbeitet = null; vonMail = mehr && mehr.mail || ""; geheim = !!(mehr && mehr.geheim);
    // Ein Datum aus einer Mail ohne Uhrzeit wird ganztägig
    if (mehr && stunde == null) $("t-ganztags").checked = true;
    if (stunde == null) stunde = gleich(d, new Date()) ? Math.min(22, new Date().getHours() + 1) : 9;
    if (mehr) { $("t-titel").value = mehr.titel; $("t-ort").value = mehr.ort || ""; }
    $("t-von").value = $("t-bis").value = tagText(d);
    $("t-vonzeit").value = zeit(stunde); $("t-biszeit").value = stunde < 23 ? zeit(stunde + 1) : "23:59";
    zeiten(); $("t-dialog").showModal(); $("t-titel").focus();
  }
  // Bei einer Reihe wird immer die ganze bearbeitet, vom ersten Tag an.
  async function bearbeite(t) {
    form(t.regel ? "Reihe bearbeiten" : "Termin bearbeiten");
    bearbeitet = t; vonMail = ""; geheim = !!t.geheim;
    const a = alsTag(t.reiheAb || t.beginn, t.ganztags), b = alsTag((t.reiheAb || t.beginn) + (t.ende - t.beginn) - (t.ganztags ? 86400 : 0), t.ganztags);
    $("t-titel").value = t.titel; $("t-ort").value = t.ort; $("t-notiz").value = t.notiz;
    $("t-von").value = tagText(a); $("t-bis").value = tagText(b);
    $("t-vonzeit").value = zeit(t.ganztags ? 9 : a.getHours() + a.getMinutes() / 60); $("t-biszeit").value = zeit(t.ganztags ? 10 : b.getHours() + b.getMinutes() / 60);
    $("t-ganztags").checked = t.ganztags;
    if (t.regel && ![...$("t-regel").options].some((o) => o.value === t.regel)) $("t-regel").append(el("option", { value: t.regel, "data-eigen": "1" }, "wie bisher"));
    $("t-regel").value = t.regel || "";
    $("t-gaeste").value = (t.gaeste || []).map((g) => g.name ? '"' + g.name.replace(/["\\]/g, "") + '" <' + g.adresse + ">" : g.adresse).join(", ");
    $("t-mehr").open = !!($("t-notiz").value || $("t-gaeste").value);
    const w = t.konto + " " + (t.absender || "");
    if ([...$("t-konto").options].some((o) => o.value === w)) $("t-konto").value = w;
    zeiten(); $("t-dialog").showModal();
  }
  $("t-ganztags").onchange = zeiten;
  // Das Ende wandert mit dem Beginn
  let laenge = 0;
  const stelle = (x) => new Date($("t-" + x).value + "T" + ($("t-" + x + "zeit").value || "00:00"));
  for (const i of ["t-von", "t-vonzeit"]) {
    $(i).onfocus = () => { laenge = stelle("bis") - stelle("von"); };
    $(i).onchange = () => { const b = new Date(+stelle("von") + laenge); if (laenge >= 0 && !isNaN(b)) { $("t-bis").value = tagText(b); $("t-biszeit").value = zeit(b.getHours() + b.getMinutes() / 60); } };
  }
  $("t-abbruch").onclick = () => $("t-dialog").close();
  $("t-form").onsubmit = async (e) => {
    e.preventDefault();
    const g = $("t-ganztags").checked, w = (x) => $("t-" + x).value + (g ? "" : "T" + $("t-" + x + "zeit").value), [konto, von] = $("t-konto").value.split(" ");
    $("t-sichern").disabled = true;
    try {
      const d = await api("termine", { id: bearbeitet ? bearbeitet.id : 0, titel: $("t-titel").value, ort: $("t-ort").value, notiz: $("t-notiz").value, beginn: w("von"), ende: w("bis"), ganztags: g,
        zone: ZONE, regel: $("t-regel").value, gaeste: $("t-gaeste").value, konto: Number(konto) || 0, von: von || "", mail: vonMail, geheim });
      $("t-dialog").close();
      if (d.hinweis) melde(d.hinweis, true); else melde($("t-gaeste").value.trim() ? "Gespeichert, die Gäste bekommen eine Mail" : "Gespeichert");
      zeichne(true);
    } catch (x) { $("t-fehler").textContent = x.message; $("t-fehler").hidden = false; }
    $("t-sichern").disabled = false;
  };

  // ---------- Bedienung ----------
  $("kal-vor").onclick = () => schritt(-1);
  $("kal-nach").onclick = () => schritt(1);
  $("kal-heute").onclick = () => gehe(sicht, heute());
  $("termin-neu").onclick = () => neu(tag);
  for (const k of document.querySelectorAll("[data-sicht]")) k.onclick = () => gehe(k.dataset.sicht, tag);
  document.addEventListener("keydown", (e) => {
    if (e.target.closest("input, textarea, select, dialog") || e.ctrlKey || e.metaKey || e.altKey) return;
    const t = { ArrowLeft: () => schritt(-1), ArrowRight: () => schritt(1), h: () => gehe(sicht, heute()), m: () => gehe("monat", tag), w: () => gehe("woche", tag), l: () => gehe("liste", tag), n: () => neu(tag) }[e.key.length === 1 ? e.key.toLowerCase() : e.key];
    if (t) { e.preventDefault(); t(); }
  });
  window.addEventListener("hashchange", lies);
  // Schmale Fenster beginnen mit der Liste, der Monat passt dort nicht.
  if (matchMedia("(max-width: 700px)").matches) sicht = "liste";
  api("ordner").then((d) => {
    konten = d.konten;
    $("t-konto").replaceChildren(...konten.flatMap((k) => k.absender.map((a) => el("option", { value: k.id + " " + a }, a))));
    $("t-einladen").hidden = !konten.length;
  }, scheitert);
  lies();
  new EventSource("/api/ereignisse").onmessage = () => { if (!$("t-dialog").open && !$("t-blick").open) zeichne(true); };
})();
