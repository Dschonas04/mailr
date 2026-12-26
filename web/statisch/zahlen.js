"use strict";
(function () {
  const z = (n) => n.toLocaleString("de-DE");
  const TAGE = ["Mo", "Di", "Mi", "Do", "Fr", "Sa", "So"];
  const LANG = ["Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag", "Sonntag"];
  const groesse = (n) => n < 1 << 20 ? z(Math.ceil(n / 1024)) + " KB" : n < 1 << 30 ? z(Math.round(n / (1 << 20))) + " MB" : (n / (1 << 30)).toLocaleString("de-DE", { maximumFractionDigits: 1 }) + " GB";
  const kachel = (wert, name) => el("div", { class: "zahl" }, el("strong", {}, wert), el("span", {}, name));

  // Säulen mit Beschriftung. Der genaue Wert steht im Titel und für Vorleser im Text.
  function saeulen(titel, werte, namen, jede) {
    const hoechste = Math.max(1, ...werte);
    return el("figure", { class: "karte saeulen" }, el("figcaption", {}, titel), el("div", { class: "reihe" }, ...werte.map((n, i) => {
      const balken = el("i");
      balken.style.height = (n ? Math.max(2, 100 * n / hoechste) : 0) + "%";
      return el("div", { title: namen(i) + ": " + z(n), role: "img", "aria-label": namen(i) + ": " + n }, el("div", { class: "platz" }, balken), el("small", {}, i % jede ? "" : namen(i, true)));
    })));
  }
  function liste(titel, l) {
    const hoechste = l.length ? l[0].anzahl : 1;
    return el("section", { class: "karte" }, el("h2", {}, titel), ...(l.length ? l.map((p) => {
      const balken = el("i");
      balken.style.width = 100 * p.anzahl / hoechste + "%";
      return el("div", { class: "rang", title: p.adresse }, el("span", { class: "wer" }, p.name), el("div", { class: "bahn" }, balken), el("span", { class: "muted" }, z(p.anzahl)));
    }) : [el("p", { class: "muted" }, "Noch niemand")]));
  }

  async function lade() {
    const d = await api("zahlen?jahr=" + $("jahr").value);
    const wahl = $("jahr").value;
    $("jahr").replaceChildren(el("option", { value: 0 }, "Alles"), ...d.jahre.map((j) => el("option", { value: j }, j)));
    $("jahr").value = wahl;
    if (!d.empfangen && !d.gesendet) { $("zahlen").replaceChildren(el("div", { class: "leer" }, el("strong", {}, "Noch keine Mails"), "Sobald Post da ist, steht hier die Auswertung.")); return; }
    const spitze = d.stunden.indexOf(Math.max(...d.stunden)), tag = d.tage.indexOf(Math.max(...d.tage));
    const saetze = [];
    if (d.empfangen) saetze.push("Die meiste Post kommt am " + LANG[tag] + ", am häufigsten zwischen " + spitze + " und " + (spitze + 1) + " Uhr.");
    if (d.rekordMails > 1) saetze.push("Rekord: " + z(d.rekordMails) + " Mails am " + new Date(d.rekord + "T12:00").toLocaleDateString("de-DE", { dateStyle: "long" }) + ".");
    if (d.gespraechLaenge > 1) saetze.push("Längstes Gespräch: „" + (d.gespraech || "ohne Betreff") + "“ mit " + z(d.gespraechLaenge) + " Mails.");
    $("zahlen").replaceChildren(
      el("div", { class: "zahlen" }, kachel(z(d.empfangen), "empfangen"), kachel(z(d.gesendet), "gesendet"), kachel(z(d.ungelesen), "ungelesen"), kachel(groesse(d.groesse), "Umfang")),
      el("p", {}, saetze.join(" ")),
      el("div", { class: "zahlen-paar" }, saeulen("Empfangen nach Uhrzeit", d.stunden, (i, kurz) => kurz ? String(i) : i + " Uhr", 3), saeulen("Empfangen nach Wochentag", d.tage, (i, kurz) => (kurz ? TAGE : LANG)[i], 1)),
      el("div", { class: "zahlen-paar" }, liste("Schreiben am meisten", d.absender), liste("Bekommen am meisten", d.empfaenger)));
  }
  const los = () => lade().catch((e) => $("zahlen").replaceChildren(el("p", { class: "fehler" }, e.message)));
  $("jahr").onchange = los;
  los();
})();
