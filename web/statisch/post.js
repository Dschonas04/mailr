"use strict";
(function () {
  const SEITE = 60;
  const GELESEN = 1, STERN = 2, BEANTWORTET = 4, ANHANG = 8;
  const ROLLEN = { eingang: ["inbox", "Eingang"], gesendet: ["send", "Gesendet"], entwuerfe: ["file-pen-line", "Entwürfe (Server)"], papierkorb: ["trash-2", "Papierkorb"],
    spam: ["shield-alert", "Spam"], archiv: ["archive", "Archiv"], alle: ["mails", "Alle Nachrichten"] };
  let konten = [], ordner = [], entwuerfe = 0;
  let ort = { art: "eingaenge", ordner: 0 }; // eingaenge, ordner, entwuerfe
  let mails = [], gesamt = 0, laedt = false, lauf = 0, abbruch = null;
  let auswahl = new Set(), letzte = -1, offen = 0, brief = null, relevanz = false;
  const filter = new Set();
  const liste = $("liste"), lesen = $("lesen"), haupt = document.querySelector("main.post");

  // ---------- Meldungen ----------
  let uhr;
  function melde(text, knopf, tun, dauer) {
    const m = $("meldung");
    m.classList.remove("schlecht");
    m.replaceChildren(el("span", {}, text));
    if (knopf) m.append(el("button", { type: "button", onclick: () => { m.hidden = true; tun(); } }, knopf));
    m.hidden = false;
    clearTimeout(uhr);
    uhr = setTimeout(() => { m.hidden = true; }, dauer || (knopf ? 7000 : 3500));
  }
  function scheitert(e) {
    if (e.name === "AbortError") return;
    melde(e.message);
    $("meldung").classList.add("schlecht");
  }

  // ---------- Ordner ----------
  const ordnername = (o) => o.rolle && ROLLEN[o.rolle] ? ROLLEN[o.rolle][1] : o.name;

  async function ladeOrdner() {
    const d = await api("ordner");
    konten = d.konten; ordner = d.ordner; entwuerfe = d.entwuerfe;
    zeichneOrdner();
  }

  function eintrag(ziel, bild, name, neu, aktiv, tiefe, o) {
    const a = el("a", { href: ziel, class: (aktiv ? "aktiv " : "") + (neu ? "neues" : ""), title: name }, symbol(bild), el("span", { class: "name" }, name),
      neu ? el("span", { class: "zahl-neu" }, String(neu)) : null);
    if (tiefe) a.style.paddingLeft = 10 + tiefe * 14 + "px";
    if (o) {
      a.addEventListener("dragover", (e) => { if (e.dataTransfer.types.includes("text/mailr")) { e.preventDefault(); a.classList.add("ziel"); } });
      a.addEventListener("dragleave", () => a.classList.remove("ziel"));
      a.addEventListener("drop", (e) => { e.preventDefault(); a.classList.remove("ziel"); verschiebe(JSON.parse(e.dataTransfer.getData("text/mailr")), o); });
    }
    return a;
  }

  function zeichneOrdner() {
    const neu = ordner.filter((o) => o.rolle === "eingang").reduce((n, o) => n + o.ungelesen, 0);
    const teile = [eintrag("#", "inbox", konten.length > 1 ? "Alle Eingänge" : "Eingang", neu, ort.art === "eingaenge", 0,
      konten.length === 1 ? ordner.find((o) => o.rolle === "eingang") : null),
      eintrag("#entwuerfe", "file-pen-line", "Entwürfe", entwuerfe, ort.art === "entwuerfe", 0)];
    for (const k of konten) {
      teile.push(el("div", { class: "konto-titel", title: k.adresse }, el("span", {}, k.name), k.stand.fehler ? symbol("circle-alert") : null));
      if (k.stand.fehler) teile.push(el("div", { class: "konto-stand schlecht" }, k.stand.fehler));
      else if (k.stand.laeuft) teile.push(el("div", { class: "konto-stand" }, k.stand.text));
      for (const o of ordner.filter((x) => x.konto === k.id)) {
        if (o.rolle === "eingang" && konten.length === 1) continue;
        const teil = o.rolle || !o.trenner ? [ordnername(o)] : o.name.split(o.trenner);
        teile.push(eintrag("#ordner/" + o.id, ROLLEN[o.rolle] ? ROLLEN[o.rolle][0] : "folder", teil[teil.length - 1],
          ["gesendet", "papierkorb", "spam", "alle"].includes(o.rolle) ? 0 : o.ungelesen, ort.art === "ordner" && ort.ordner === o.id, teil.length - 1, o));
      }
    }
    $("ordner").replaceChildren(...teile);
    const n = document.title.replace(/^\(\d+\) /, "");
    document.title = neu ? "(" + neu + ") " + n : n;
  }

  // ---------- Liste ----------
  function zeile() {
    const q = [$("suche").value.trim(), ...filter].filter(Boolean);
    // In „Alle Eingänge“ sucht das Suchfeld überall, ohne Eingabe zeigt es die Eingänge.
    if (ort.art === "eingaenge" && !$("suche").value.trim()) q.push("in:eingang");
    return q.join(" ");
  }
  const dauer = (us) => us < 1000 ? us + " µs" : (us / 1000).toLocaleString("de-DE", { maximumFractionDigits: 1 }) + " ms";
  async function hole(ab, anzahl) {
    const p = new URLSearchParams({ q: zeile(), ab, anzahl, ordner: ort.art === "ordner" ? ort.ordner : 0 });
    if (relevanz && $("suche").value.trim()) p.set("sort", "relevanz");
    return api("suche?" + p, undefined, "GET", abbruch && abbruch.signal);
  }

  // Neue Suche. still: nach einer Änderung auffrischen, Auswahl und Stelle bleiben.
  async function suche(still) {
    if (ort.art === "entwuerfe") return zeigeEntwuerfe();
    if (abbruch) abbruch.abort();
    abbruch = new AbortController();
    const nr = ++lauf;
    laedt = true;
    try {
      const f = await hole(0, still ? Math.min(200, Math.max(SEITE, mails.length)) : SEITE);
      if (nr !== lauf) return;
      const mehr = still && mails.length > 200;
      mails = mehr ? f.mails.concat(mails.slice(200)) : f.mails;
      gesamt = f.gesamt;
      const da = new Set(mails.map((m) => m.id));
      auswahl = new Set(still ? [...auswahl].filter((i) => da.has(i)) : []);
      const gefragt = $("suche").value.trim() !== "";
      $("sortierung").hidden = !gefragt;
      $("anzahl").textContent = gesamt.toLocaleString("de-DE") + (gefragt ? " Treffer, " + dauer(f.mikros) : gesamt === 1 ? " Mail" : " Mails");
      $("hinweise").hidden = !konten.length || !f.hinweise || !f.hinweise.length;
      $("hinweise").textContent = (f.hinweise || []).join(". ");
      const oben = liste.scrollTop;
      zeichneListe();
      liste.scrollTop = still ? oben : 0;
    } catch (e) { scheitert(e); } finally { if (nr === lauf) laedt = false; }
  }
  async function weiter() {
    if (laedt || mails.length >= gesamt || ort.art === "entwuerfe") return;
    laedt = true;
    const nr = lauf;
    try {
      const f = await hole(mails.length, SEITE);
      if (nr !== lauf) return;
      const da = new Set(mails.map((m) => m.id));
      const neu = f.mails.filter((m) => !da.has(m.id));
      if (!f.mails.length) gesamt = mails.length;
      mails.push(...neu);
      liste.append(...neu.map(zeichneMail));
    } catch (e) { scheitert(e); } finally { if (nr === lauf) laedt = false; }
  }
  liste.addEventListener("scroll", () => { if (liste.scrollTop + liste.clientHeight > liste.scrollHeight - 600) weiter(); }, { passive: true });

  const heute = new Date();
  function wann(t) {
    const d = new Date(t * 1000);
    if (d.toDateString() === new Date().toDateString()) return d.toLocaleTimeString("de-DE", { hour: "2-digit", minute: "2-digit" });
    return d.toLocaleDateString("de-DE", d.getFullYear() === heute.getFullYear() ? { day: "2-digit", month: "short" } : { day: "2-digit", month: "2-digit", year: "2-digit" });
  }
  const stuecke = (s) => (s || []).map((x) => x.m ? el("mark", {}, x.t) : x.t);

  function zeichneMail(m) {
    const o = ordner.find((x) => x.id === m.ordner);
    const gesendet = o && o.rolle === "gesendet";
    const stern = el("button", { type: "button", class: "sternknopf" + (m.marken & STERN ? " an" : ""), title: "Stern (S)", "aria-label": "Stern",
      onclick: (e) => { e.stopPropagation(); aktion([m.id], m.marken & STERN ? "ohnestern" : "stern"); } }, symbol("star"));
    const z = el("div", { class: "zeile-mail" + (m.marken & GELESEN ? "" : " ungelesen") + (m.id === offen ? " offen" : "") + (auswahl.has(m.id) ? " gewaehlt" : ""),
      role: "option", id: "m" + m.id, "aria-selected": auswahl.has(m.id) ? "true" : "false", draggable: "true" },
      el("span", { class: "wahlfeld" }, el("span", { class: "punkt" }), el("input", { type: "checkbox", tabindex: "-1", "aria-label": "Auswählen", ...(auswahl.has(m.id) ? { checked: true } : {}) })),
      el("span", { class: "wer" }, gesendet ? "An: " + m.an : m.absender || "(ohne Absender)"),
      el("span", { class: "wann" }, wann(m.datum)),
      el("span", { class: "was" }, ...(m.betreff === "..." ? ["(verschlüsselter Betreff)"] : m.betreff ? stuecke(m.titel) : ["(ohne Betreff)"])),
      el("span", { class: "marken" }, m.marken & BEANTWORTET ? symbol("reply") : null, m.marken & ANHANG ? symbol("paperclip") : null, stern),
      el("span", { class: "stelle" }, ...stuecke(m.ausschnitt)));
    z.onclick = (e) => {
      const i = mails.indexOf(mails.find((x) => x.id === m.id));
      if (e.shiftKey && letzte >= 0) {
        for (let j = Math.min(i, letzte); j <= Math.max(i, letzte); j++) auswahl.add(mails[j].id);
      } else if (e.ctrlKey || e.metaKey || e.target.closest(".wahlfeld")) {
        if (!auswahl.delete(m.id)) auswahl.add(m.id);
        letzte = i;
      } else {
        auswahl.clear(); letzte = i;
        zeichneAuswahl(); oeffne(m.id); return;
      }
      zeichneAuswahl();
    };
    z.ondragstart = (e) => {
      e.dataTransfer.setData("text/mailr", JSON.stringify(auswahl.has(m.id) ? [...auswahl] : [m.id]));
      e.dataTransfer.effectAllowed = "move";
    };
    return z;
  }
  function zeichneListe() {
    if (!mails.length) {
      const leer = !konten.length ? ["Noch kein Postfach", el("p", {}, el("a", { class: "knopf primaer", href: "/einstellungen" }, "Postfach hinzufügen"))]
        : [zeile().replace("in:eingang", "").trim() ? "Nichts gefunden" : ort.art === "eingaenge" ? "Alles erledigt" : "Hier ist nichts"];
      liste.replaceChildren(el("div", { class: "lesen-leer" }, ...leer));
    } else liste.replaceChildren(...mails.map(zeichneMail));
    zeichneAuswahl();
  }
  function zeichneAuswahl() {
    liste.classList.toggle("waehlt", auswahl.size > 0);
    $("auswahlzeile").hidden = !auswahl.size;
    $("filterzeile").hidden = auswahl.size > 0;
    $("auswahlzahl").textContent = auswahl.size + " ausgewählt";
    for (const z of liste.querySelectorAll(".zeile-mail")) {
      const id = Number(z.id.slice(1)), an = auswahl.has(id);
      z.classList.toggle("gewaehlt", an);
      z.classList.toggle("offen", id === offen);
      z.setAttribute("aria-selected", String(an));
      z.querySelector("input").checked = an;
    }
    if (offen) liste.setAttribute("aria-activedescendant", "m" + offen);
  }

  // ---------- Lesen ----------
  function leer() {
    offen = 0;
    document.documentElement.classList.remove("liest");
    lesen.replaceChildren(el("div", { class: "lesen-leer" }, el("p", {}, "Wähle eine Mail aus."),
      el("dl", {}, ...[["J K", "nächste, vorige"], ["R", "antworten"], ["A", "allen antworten"], ["F", "weiterleiten"], ["E", "archivieren"], ["Entf", "Papierkorb"],
        ["V", "verschieben"], ["U", "ungelesen"], ["S", "Stern"], ["N", "neue Mail"], ["/", "suchen"]].flatMap(([k, t]) => [el("dt", {}, el("kbd", {}, k)), el("dd", {}, t)]))));
  }

  let gelesenes = null;
  async function oeffne(id) {
    offen = id;
    zeichneAuswahl();
    document.documentElement.classList.add("liest");
    try {
      const d = await api("mail/" + id);
      if (offen !== id) return;
      gelesenes = d;
      zeichneMailOffen(d);
      if (!(d.mail.marken & GELESEN)) aktion([id], "gelesen", true);
    } catch (e) { scheitert(e); }
  }
  function groesse(n) { return n < 1024 ? n + " B" : n < 1 << 20 ? Math.round(n / 1024) + " KB" : (n / (1 << 20)).toLocaleString("de-DE", { maximumFractionDigits: 1 }) + " MB"; }

  function zeichneMailOffen(d) {
    const m = d.mail, k = (bild, titel, f, klasse) => el("button", { type: "button", class: "symbolknopf " + (klasse || ""), title: titel, "aria-label": titel, onclick: f }, symbol(bild));
    const o = ordner.find((x) => x.id === m.ordner) || {};
    const endgueltig = o.rolle === "papierkorb" || o.rolle === "spam";
    const kopf = el("div", { class: "lesen-kopf" }, el("h1", {}, m.betreff || "(ohne Betreff)"),
      el("div", { class: "lesen-wer" }, el("span", { class: "kuerzel", "aria-hidden": "true" }, (d.absender || "?").replace(/[^\p{L}\p{N} ]/gu, "").split(/\s+/).filter(Boolean).slice(0, 2).map((w) => [...w][0]).join("").toUpperCase() || "?"),
        el("div", {}, el("strong", {}, d.absender), " ", el("span", { class: "muted" }, d.adresse), el("div", { class: "muted klein" }, "an " + m.an + (m.cc ? ", Cc " + m.cc : ""))),
        el("time", {}, new Date(m.datum * 1000).toLocaleString("de-DE", { dateStyle: "medium", timeStyle: "short" }))));
    const teile = [el("div", { class: "lesen-knoepfe" },
      k("chevron-left", "Zurück zur Liste", leerUndZeichne, "nur-schmal"),
      el("button", { type: "button", onclick: () => antworte(d, false), title: "Antworten (R)" }, symbol("reply"), "Antworten"),
      k("reply-all", "Allen antworten (A)", () => antworte(d, true)), k("forward", "Weiterleiten (F)", () => leiteWeiter(d)),
      el("span", { class: "luecke" }),
      k("archive", "Archivieren (E)", () => wegMit("archiv")), k("folder-input", "Verschieben (V)", () => wohin(ziele())),
      k("mail", "Als ungelesen markieren (U)", () => aktion([m.id], "ungelesen")),
      o.rolle === "spam" ? k("inbox", "Kein Spam, in den Eingang", () => wegMit("eingang")) : k("shield-alert", "Spam", () => wegMit("spam")),
      k("trash-2", endgueltig ? "Endgültig löschen" : "In den Papierkorb (Entf)", () => wegMit(endgueltig ? "loeschen" : "papierkorb")),
      k("code", "Quelltext", () => window.open("/api/mail/" + m.id + "/quelle", "_blank", "noopener"))), kopf];
    if (d.anhaenge.length) teile.push(el("div", { class: "beilagen" }, ...d.anhaenge.map((a) =>
      el("a", { class: "beilage", href: "/api/mail/" + m.id + "/anhang/" + a.nr, download: a.name }, symbol("paperclip"), a.name, el("span", { class: "muted klein" }, groesse(a.groesse))))));
    if (d.abmelden) teile.push(el("div", { class: "bilderleiste" }, symbol("mail"), "Diese Mail kommt über einen Verteiler.",
      el("button", { type: "button", class: "klein", title: d.abmelden, onclick: () => bestelleAb(d) }, "Abbestellen")));
    teile.push(...zeichnePGP(d));
    teile.push(...(d.termine || []).map((t) => zeichneTermin(d, t)));
    if (d.erkannt) teile.push(zeichneErkannt(d));
    if (d.html) {
      const rahmen = el("iframe", { sandbox: "allow-popups allow-popups-to-escape-sandbox", referrerpolicy: "no-referrer", title: "Inhalt der Mail", src: "/api/mail/" + m.id + "/html" });
      if (d.fremd) {
        const b = el("div", { class: "bilderleiste" }, symbol("image"), (d.zaehlpixel ? (d.zaehlpixel === 1 ? "1 Zählpixel" : d.zaehlpixel + " Zählpixel") + " blockiert. " : "") + "Bilder von fremden Servern sind gesperrt. Beim Laden erfährt der Absender, dass du die Mail liest.",
          el("button", { type: "button", class: "klein", onclick: () => { rahmen.src = "/api/mail/" + m.id + "/html?bilder=1"; b.remove(); } }, "Bilder laden"));
        teile.push(b);
      }
      teile.push(rahmen);
    } else teile.push(el("div", { class: "lesen-text", tabindex: "0" }, ...textMitLinks(d.text)));
    if (d.gespraech.length > 1) teile.push(el("div", { class: "gespraech", "aria-label": "Gespräch" }, ...d.gespraech.map((g) =>
      el("button", { type: "button", class: g.id === m.id ? "aktiv" : "", onclick: () => oeffne(g.id) }, el("span", {}, g.absender), el("span", { class: "muted" }, g.text), el("span", { class: "muted" }, wann(g.datum))))));
    lesen.replaceChildren(...teile);
  }
  function zeichnePGP(d) {
    const p = d.pgp, aus = [];
    const zeile = (bild, text, schlecht, ...mehr) => aus.push(el("div", { class: "bilderleiste" + (schlecht ? " schlecht" : "") }, symbol(bild), el("span", {}, text), ...mehr));
    if (p && p.fehler) zeile("lock", p.fehler, true, /Einstellungen/.test(p.fehler) ? el("a", { class: "knopf klein", href: "/einstellungen#pgp" }, "Einstellungen") : null);
    else if (p) {
      const zu = p.verschluesselt ? "Verschlüsselt. " : "";
      const titel = "Schlüssel " + p.schluessel;
      const satz = { gut: "Unterschrift gültig" + (p.geprueft ? "." : ", der Fingerabdruck ist noch nicht verglichen."), fremd: "Die Unterschrift gehört nicht zur Adresse des Absenders!", falsch: "Die Unterschrift ist ungültig, die Mail wurde verändert oder beschädigt!",
        unbekannt: "Unterschrieben, aber der Schlüssel fehlt hier.", "": p.verschluesselt ? "Nicht unterschrieben: der Absender ist nicht belegt." : "" }[p.unterschrift];
      zeile(p.unterschrift === "gut" ? "shield-check" : p.verschluesselt ? "lock" : "shield-alert", zu + satz, ["fremd", "falsch"].includes(p.unterschrift), p.schluessel ? el("span", { class: "luecke", title: titel }) : null);
    }
    if (d.schluessel && d.schluessel.length) zeile("key-round", d.schluesselAnders ? "Diese Mail bringt einen anderen Schlüssel mit als den bekannten. Frag auf einem anderen Weg nach, bevor du ihn übernimmst." : "Diese Mail enthält den Schlüssel von " + d.adresse + ".", d.schluesselAnders,
      el("button", { type: "button", class: "klein", title: d.schluessel.map((s) => s.fingerabdruck).join(", "), onclick: async () => {
        if (d.schluesselAnders && !confirm("Den neuen Schlüssel trotzdem übernehmen?")) return;
        try { await api("mail/" + d.mail.id + "/schluessel", {}); melde("Schlüssel übernommen, du kannst jetzt verschlüsselt antworten"); oeffne(d.mail.id); } catch (e) { scheitert(e); }
      } }, "Schlüssel übernehmen"));
    return aus;
  }
  const STAND = { ja: "Zugesagt", vielleicht: "Mit Vorbehalt", nein: "Abgesagt" };
  function kalenderblatt(d) {
    return el("div", { class: "blatt", "aria-hidden": "true" }, el("small", {}, d.toLocaleDateString("de-DE", { month: "short" })), el("strong", {}, String(d.getDate())), el("small", {}, d.toLocaleDateString("de-DE", { weekday: "short" })));
  }
  function zeichneTermin(d, t) {
    const mach = async (tun, text) => {
      try { await tun(); melde(text); const n = await api("mail/" + d.mail.id); if (offen === d.mail.id) { gelesenes = n; zeichneMailOffen(n); } } catch (e) { scheitert(e); }
    };
    const wer = t.organisator.name || t.organisator.adresse, tag = alsTag(t.beginn, t.ganztags);
    const zeilen = [el("strong", {}, t.titel || "(ohne Titel)")];
    if (t.beginn) zeilen.push(el("div", {}, zeitraum(t) + (t.regel ? ", wiederholt sich" : "")));
    if (t.ort) zeilen.push(el("div", { class: "muted" }, ...textMitLinks(t.ort).slice(0, -1)));
    const knoepfe = [];
    if (t.methode === "REPLY") {
      for (const g of t.gaeste || []) zeilen.push(el("div", {}, (g.name || g.adresse) + ": " + (STAND[g.stand] || "keine Antwort")));
    } else {
      if (wer) zeilen.push(el("div", { class: "muted" }, "Von " + wer + (t.gaeste && t.gaeste.length > 1 ? ", " + t.gaeste.length + " Eingeladene" : "")));
      if (t.gleichzeitig.length) zeilen.push(el("div", { class: "warnung" }, "Überschneidet sich mit: " + t.gleichzeitig.join(", ")));
      if (t.abgesagt || t.methode === "CANCEL") zeilen.push(el("div", { class: "warnung" }, "Der Termin ist abgesagt."));
      else if (t.veraltet) zeilen.push(el("div", { class: "muted" }, "Im Kalender steht schon eine neuere Fassung."));
      else if (!t.da) knoepfe.push(el("button", { type: "button", onclick: () => mach(() => api("mail/" + d.mail.id + "/termine", {}), "Im Kalender eingetragen") }, symbol("calendar"), "In den Kalender"));
      else if (t.einladung) for (const [a, text] of [["ja", "Zusagen"], ["vielleicht", "Vielleicht"], ["nein", "Absagen"]]) {
        knoepfe.push(el("button", { type: "button", class: t.antwort === a ? "primaer" : "", "aria-pressed": String(t.antwort === a), title: "Schickt eine Antwort an " + t.organisator.adresse,
          onclick: () => mach(() => api("termine/" + t.id + "/antwort", { antwort: a }), "Antwort an " + wer + " verschickt") }, text));
      }
      if (t.da) knoepfe.push(el("a", { class: "klein", href: "/kalender#monat/" + tagText(tag) }, "Im Kalender zeigen"));
    }
    return el("div", { class: "terminkarte" + (t.abgesagt ? " abgesagt" : "") }, t.beginn ? kalenderblatt(tag) : null, el("div", { class: "was" }, ...zeilen, knoepfe.length ? el("div", { class: "knoepfe" }, ...knoepfe) : null));
  }
  function zeichneErkannt(d) {
    const e = d.erkannt, tag = new Date(e.tag + "T00:00");
    const p = new URLSearchParams({ titel: d.mail.betreff.replace(/^((re|aw|fwd|wg):\s*)+/i, ""), tag: e.tag, zeit: e.zeit, ort: e.ort || "", mail: d.kennung, geheim: d.pgp && d.pgp.verschluesselt ? "1" : "" });
    return el("div", { class: "bilderleiste" }, symbol("calendar"), "„" + e.text + "“: " + tag.toLocaleDateString("de-DE", { weekday: "long", day: "numeric", month: "long", year: "numeric" }) + (e.zeit ? ", " + e.zeit + " Uhr" : ""),
      el("a", { class: "knopf klein", href: "/kalender#neu?" + p }, "Termin daraus machen"));
  }
  // Mailr ruft die Adresse nicht selbst auf: beim Abbestellen erfährt der
  // Absender, dass es die eigene Adresse gibt. Das soll man vorher wissen.
  function bestelleAb(d) {
    const u = new URL(d.abmelden);
    if (u.protocol === "mailto:") {
      schreibe({ konto: d.mail.konto, von: empfangenAls(d.mail), an: decodeURIComponent(u.pathname), betreff: u.searchParams.get("subject") || "Abbestellen", text: u.searchParams.get("body") || "Bitte streichen Sie mich aus dem Verteiler." }, "Abbestellen");
      return;
    }
    if (confirm("Die Seite zum Abbestellen auf " + u.host + " öffnen? Bei Spam besser nicht: der Absender sieht dann, dass die Adresse gelesen wird.")) window.open(u.href, "_blank", "noopener,noreferrer");
  }
  function leerUndZeichne() { leer(); zeichneAuswahl(); }

  function textMitLinks(t) {
    return t.split("\n").flatMap((z) => {
      const teile = z.split(/(https?:\/\/[^\s<>"]+[^\s<>".,;:!?)\]])/g).map((s, i) => i % 2 ? el("a", { href: s, target: "_blank", rel: "noopener noreferrer" }, s) : s);
      return [z.startsWith(">") ? el("span", { class: "zitat" }, ...teile) : el("span", {}, ...teile), "\n"];
    });
  }

  // ---------- Aktionen ----------
  const ziele = () => auswahl.size ? [...auswahl] : offen ? [offen] : [];

  async function aktion(ids, art, still) {
    if (!ids.length) return;
    const marke = { gelesen: [GELESEN, 0], ungelesen: [0, GELESEN], stern: [STERN, 0], ohnestern: [0, STERN] }[art];
    const alt = new Map();
    if (marke) for (const m of mails) if (ids.includes(m.id)) { // sofort zeigen, bei Fehler zurück
      alt.set(m.id, m.marken);
      m.marken = (m.marken | marke[0]) & ~marke[1];
      const z = $("m" + m.id);
      if (z) z.replaceWith(zeichneMail(m));
    }
    zeichneAuswahl();
    try {
      await api("aktion", { ids, art });
      if (!still && auswahl.size) { auswahl.clear(); zeichneAuswahl(); }
    } catch (e) {
      for (const m of mails) if (alt.has(m.id)) m.marken = alt.get(m.id);
      zeichneListe(); scheitert(e);
    }
  }

  // Mails aus der Liste nehmen und die nächste öffnen
  function raus(ids) {
    const weg = new Set(ids);
    const i = mails.findIndex((m) => m.id === offen);
    const naechste = weg.has(offen) ? mails.slice(i + 1).find((m) => !weg.has(m.id)) || mails.slice(0, Math.max(0, i)).reverse().find((m) => !weg.has(m.id)) : null;
    const warOffen = weg.has(offen);
    mails = mails.filter((m) => !weg.has(m.id));
    gesamt = Math.max(mails.length, gesamt - ids.length);
    for (const id of ids) { auswahl.delete(id); const z = $("m" + id); if (z) z.remove(); }
    if (warOffen) { if (naechste && matchMedia("(min-width: 901px)").matches) oeffne(naechste.id); else leer(); }
    if (!mails.length) zeichneListe(); else zeichneAuswahl();
    if (!gesamt && ort.art === "eingaenge" && zeile() === "in:eingang") konfetti();
  }
  // Der Eingang ist leer geräumt: das darf man feiern.
  function konfetti() {
    if (vorliebe("konfetti") !== "1" || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const farben = ["#e3b341", "#c2410c", "#2f855a", "#2b6cb0", "#97266d", "#6b46c1"];
    const regen = el("div", { class: "konfetti", "aria-hidden": "true" }, ...Array.from({ length: 70 }, (_, i) => {
      const s = el("i");
      s.style.left = Math.random() * 100 + "%";
      s.style.background = farben[i % farben.length];
      s.style.animationDelay = Math.random() * 0.6 + "s";
      s.style.animationDuration = 1.6 + Math.random() * 1.4 + "s";
      return s;
    }));
    document.body.append(regen);
    setTimeout(() => regen.remove(), 3800);
  }
  async function wegTun(ids, tun, text) {
    if (!ids.length) return;
    const woher = new Map(mails.filter((m) => ids.includes(m.id)).map((m) => [m.id, m.ordner]));
    if (gelesenes && ids.includes(gelesenes.mail.id)) woher.set(gelesenes.mail.id, gelesenes.mail.ordner);
    raus(ids);
    try {
      await tun();
      melde(text, "Rückgängig", async () => {
        try {
          const nach = {};
          for (const [id, o] of woher) (nach[o] = nach[o] || []).push(id);
          for (const [o, l] of Object.entries(nach)) await api("aktion", { ids: l, art: "verschieben", ordner: Number(o) });
          suche(true);
        } catch (e) { scheitert(e); }
      });
      if (mails.length < SEITE && mails.length < gesamt) suche(true);
    } catch (e) { scheitert(e); suche(true); }
  }
  const zahl = (n, t) => (n === 1 ? "Mail " : n + " Mails ") + t;
  function wegMit(art) {
    const ids = ziele();
    if (!ids.length) return;
    if (art === "loeschen") {
      if (!confirm(zahl(ids.length, "endgültig löschen?") + " Das lässt sich nicht rückgängig machen.")) return;
      raus(ids);
      api("aktion", { ids, art }).then(() => melde(zahl(ids.length, "gelöscht")), (e) => { scheitert(e); suche(true); });
      return;
    }
    wegTun(ids, () => api("aktion", { ids, art }), zahl(ids.length, { archiv: "archiviert", papierkorb: "in den Papierkorb gelegt", spam: "als Spam einsortiert", eingang: "in den Eingang gelegt" }[art]));
  }
  function verschiebe(ids, o) { wegTun(ids, () => api("aktion", { ids, art: "verschieben", ordner: o.id }), zahl(ids.length, "nach " + ordnername(o) + " verschoben")); }

  function wohin(ids) {
    if (!ids.length) return;
    const erste = mails.find((m) => m.id === ids[0]) || gelesenes.mail;
    const d = $("wahl"), feld = el("input", { type: "text", placeholder: "Ordner suchen", "aria-label": "Ordner suchen" }), l = el("div", { class: "wohinliste" });
    const passend = () => ordner.filter((o) => o.konto === erste.konto && o.id !== erste.ordner && ordnername(o).toLowerCase().includes(feld.value.toLowerCase()));
    const nimm = (o) => { d.close(); verschiebe(ids, o); };
    const male = () => l.replaceChildren(...passend().map((o, i) => el("button", { type: "button", class: i ? "" : "vorn", onclick: () => nimm(o) }, symbol(ROLLEN[o.rolle] ? ROLLEN[o.rolle][0] : "folder"), ordnername(o))));
    feld.oninput = male;
    feld.onkeydown = (e) => { if (e.key === "Enter") { e.preventDefault(); const o = passend()[0]; if (o) nimm(o); } };
    d.replaceChildren(el("h2", {}, "Verschieben nach"), feld, l);
    male(); d.showModal(); feld.focus();
  }

  for (const b of document.querySelectorAll("[data-aktion]")) b.onclick = () => {
    const a = b.dataset.aktion;
    if (a === "wohin") wohin(ziele());
    else if (a === "archiv") wegMit(a);
    else if (a === "papierkorb") { const o = ordner.find((x) => x.id === ort.ordner); wegMit(ort.art === "ordner" && o && ["papierkorb", "spam"].includes(o.rolle) ? "loeschen" : a); }
    else aktion(ziele(), a);
  };
  $("auswahl-weg").onclick = () => { auswahl.clear(); zeichneAuswahl(); };

  // ---------- KI ----------
  async function frageKI() {
    const satz = $("suche").value.trim();
    if (!satz) { $("suche").focus(); melde("Erst eine Frage eintippen, zum Beispiel: Rechnung vom Monitor im September"); return; }
    $("suchform").classList.add("wartet");
    try { const d = await api("ki/frage", { frage: satz }); if (d.suche) { $("suche").value = d.suche; suche(); } } catch (e) { scheitert(e); }
    $("suchform").classList.remove("wartet");
  }
  if ($("ki-suche")) $("ki-suche").onclick = frageKI;
  if ($("ki-sortieren")) $("ki-sortieren").onclick = async () => {
    const ids = ziele().slice(0, 40);
    melde("Das Sprachmodell liest " + zahl(ids.length, "").trim());
    try {
      const v = await api("ki/sortieren", { ids });
      $("meldung").hidden = true;
      if (!v.length) { melde("Kein Vorschlag: alles kann bleiben, wo es ist"); return; }
      const d = $("wahl");
      const zeilen = v.map((x) => el("label", {}, el("input", { type: "checkbox", checked: true }), el("span", {}, x.betreff || "(ohne Betreff)", el("small", {}, x.von)), el("strong", {}, x.name)));
      d.replaceChildren(el("h2", {}, "Vorschlag zum Sortieren"), el("div", { class: "vorschlaege" }, ...zeilen), el("div", { class: "dialog-fuss" },
        el("button", { type: "button", onclick: () => d.close() }, "Abbrechen"),
        el("button", { type: "button", class: "primaer", onclick: () => {
          d.close();
          const nimm = v.filter((_, i) => zeilen[i].querySelector("input").checked), nach = {};
          for (const x of nimm) (nach[x.ordner] = nach[x.ordner] || []).push(x.id);
          wegTun(nimm.map((x) => x.id), async () => { for (const [o, l] of Object.entries(nach)) await api("aktion", { ids: l, art: "verschieben", ordner: Number(o) }); }, zahl(nimm.length, "sortiert"));
        } }, "Verschieben")));
      d.showModal();
    } catch (e) { scheitert(e); }
  };

  // ---------- Schreiben ----------
  let entwurf = 0, dateien = [], gemerkt = "", merkUhr;
  const form = $("schreiben");
  const kontoVon = (id) => konten.find((k) => k.id === id) || konten[0];
  const signatur = (k) => k && k.signatur ? "\n\n-- \n" + k.signatur : "";

  function schreibe(b, titel, id) {
    if (!konten.length) { location.href = "/einstellungen"; return; }
    if (!form.hidden && brief) merkeEntwurf();
    brief = b; entwurf = id || 0; dateien = [];
    $("schreiben-titel").textContent = titel;
    const mitName = konten.length > 1 && new Set(konten.map((k) => k.name)).size > 1;
    $("s-konto").replaceChildren(...konten.flatMap((k) => k.absender.map((a) => el("option", { value: k.id + " " + a }, a + (mitName && k.name !== a ? " (" + k.name + ")" : "")))));
    const k = kontoVon(b.konto);
    $("s-konto").value = k.id + " " + (k.absender.find((a) => a === b.von) || k.adresse);
    for (const f of ["an", "cc", "bcc", "betreff", "text"]) $("s-" + f).value = b[f] || "";
    for (const z of form.querySelectorAll("[data-cc]")) z.hidden = !(b.cc || b.bcc);
    gemerkt = id ? stand() : "";
    $("s-stand").textContent = "";
    zeichneBeilagen();
    setzeSchutz(!!b.verschluesselt, !!b.unterschrieben);
    pruefeSchloss();
    form.hidden = false;
    const f = b.an ? $("s-text") : $("s-an");
    f.focus();
    if (f === $("s-text")) f.setSelectionRange(0, 0), f.scrollTop = 0;
  }
  // Schloss und Schild gibt es nur, wenn die gewählte Adresse einen Schlüssel hat.
  let schloss = false, schild = false, fehlt = [], schlossUhr, schlossLauf = 0;
  function setzeSchutz(zu, unterschrieben) {
    schloss = zu; schild = unterschrieben;
    for (const [id, an] of [["s-schloss", schloss], ["s-unterschreiben", schild || schloss]]) { $(id).classList.toggle("an", an); $(id).setAttribute("aria-pressed", String(an)); }
    $("s-senden").textContent = schloss ? "Verschlüsselt senden" : "Senden";
  }
  async function pruefeSchloss() {
    const nr = ++schlossLauf;
    try {
      const d = await api("pgp/fuer?" + new URLSearchParams({ von: gewaehlt().von, an: [$("s-an").value, $("s-cc").value].filter((x) => x.trim()).join(", ") }));
      if (nr !== schlossLauf) return;
      fehlt = d.fehlt;
      $("s-schloss").hidden = $("s-unterschreiben").hidden = !d.eigen && !schloss;
      $("s-schloss").title = fehlt.length ? "Verschlüsseln geht noch nicht, es fehlt der Schlüssel von " + fehlt.join(", ") : "Verschlüsseln (OpenPGP)";
    } catch (e) { /* beim Senden wird noch einmal geprüft */ }
  }
  $("s-schloss").onclick = () => {
    if (!schloss && fehlt.length) { scheitert(new Error("Es fehlt der Schlüssel von " + fehlt.join(", "))); return; }
    if (schloss && brief.geheim && !confirm("Du antwortest auf eine verschlüsselte Mail, ihr Betreff und ihr Text stehen auch in deiner Antwort. Wirklich offen senden?")) return;
    setzeSchutz(!schloss, schild);
  };
  $("s-unterschreiben").onclick = () => { if (!schloss) setzeSchutz(false, !schild); };
  const gewaehlt = () => { const [id, von] = $("s-konto").value.split(" "); return { konto: Number(id), von }; };
  // An welche der eigenen Adressen ging die Mail? Von dort kommt auch die Antwort.
  function empfangenAls(m) {
    const da = new Set([...adressen(m.an), ...adressen(m.cc), m.von].map(nackt)), k = kontoVon(m.konto);
    return k.absender.find((a) => da.has(a.toLowerCase())) || k.adresse;
  }
  function neu() { const k = konten[0]; const o = ordner.find((x) => x.id === ort.ordner); schreibe({ konto: o ? o.konto : k && k.id, text: signatur(o ? kontoVon(o.konto) : k) }, "Neue Mail"); }
  const eigene = () => new Set(konten.flatMap((k) => k.absender.map((a) => a.toLowerCase())));
  // Teilt „Name, Vor“ <a@b>, c@d an den Kommas außerhalb von Anführungszeichen
  const adressen = (s) => (s || "").match(/(?:"[^"]*"|[^,"])+/g)?.map((x) => x.trim()).filter(Boolean) || [];
  const nackt = (s) => (s.match(/<([^>]+)>/) || [0, s])[1].trim().toLowerCase();
  const vorn = (p, s) => new RegExp("^(" + p + "):", "i").test(s) ? s : p.split("|")[0] + ": " + s;

  // Was verschlüsselt kam, geht verschlüsselt weiter.
  const geheimnis = (d) => d.pgp && d.pgp.verschluesselt && !d.pgp.fehler ? { verschluesselt: true, geheim: true } : {};
  function antworte(d, alle) {
    const m = d.mail, ich = eigene();
    let an = d.antwortAn, cc = [];
    if (ich.has(nackt(an))) an = m.an; // auf eine eigene gesendete Mail
    if (alle) {
      const schon = new Set([...ich, ...adressen(an).map(nackt)]);
      cc = [...adressen(m.an), ...adressen(m.cc)].filter((x) => !schon.has(nackt(x)) && schon.add(nackt(x)));
    }
    const zeit = new Date(m.datum * 1000).toLocaleString("de-DE", { dateStyle: "medium", timeStyle: "short" });
    schreibe({ konto: m.konto, von: empfangenAls(m), an, cc: cc.join(", "), betreff: vorn("Re|Aw", m.betreff), antwort: m.id, ...geheimnis(d),
      text: signatur(kontoVon(m.konto)) + "\n\nAm " + zeit + " schrieb " + d.absender + ":\n" + d.text.trimEnd().split("\n").map((z) => ">" + (z.startsWith(">") ? "" : " ") + z).join("\n") }, "Antwort");
  }
  function leiteWeiter(d) {
    const m = d.mail;
    schreibe({ konto: m.konto, von: empfangenAls(m), betreff: vorn("Fwd|Wg", m.betreff), weiter: m.id, ...geheimnis(d), weiterAnhaenge: d.anhaenge.map((a) => a.nr), namen: d.anhaenge.map((a) => a.name),
      text: signatur(kontoVon(m.konto)) + "\n\n---------- Weitergeleitete Nachricht ----------\nVon: " + m.von + "\nDatum: " + new Date(m.datum * 1000).toLocaleString("de-DE") +
        "\nBetreff: " + m.betreff + "\nAn: " + m.an + "\n\n" + d.text }, "Weiterleiten");
  }
  function lies() {
    const b = { ...gewaehlt(), antwort: brief.antwort, weiter: brief.weiter, weiterAnhaenge: brief.weiterAnhaenge, verschluesselt: schloss, unterschrieben: schild };
    for (const f of ["an", "cc", "bcc", "betreff", "text"]) b[f] = $("s-" + f).value;
    return b;
  }
  const stand = () => JSON.stringify(lies());
  async function merkeEntwurf() {
    clearTimeout(merkUhr);
    const s = stand(), b = brief;
    if (s === gemerkt || (!entwurf && !$("s-an").value && !$("s-betreff").value && $("s-text").value.trim() === signatur(kontoVon(gewaehlt().konto)).trim())) return;
    gemerkt = s;
    try {
      const d = await api("entwuerfe/" + entwurf, JSON.parse(s));
      if (brief === b) { entwurf = d.id; $("s-stand").textContent = "Entwurf gespeichert"; }
      ladeOrdner().catch(() => {});
    } catch (e) { gemerkt = ""; scheitert(e); }
  }
  form.addEventListener("input", (e) => {
    clearTimeout(merkUhr);
    $("s-stand").textContent = "";
    merkUhr = setTimeout(merkeEntwurf, 1500);
    if (["s-an", "s-cc", "s-konto"].includes(e.target.id)) { clearTimeout(schlossUhr); schlossUhr = setTimeout(pruefeSchloss, 400); }
    if (e.target.getAttribute("list") === "kontakte") kontakte(e.target);
  });
  async function kontakte(feld) {
    const teile = feld.value.split(","), q = teile.pop().trim();
    if (q.length < 2 || q.includes(">")) return;
    try {
      const vor = teile.length ? teile.join(",").trim() + ", " : "";
      $("kontakte").replaceChildren(...(await api("kontakte?q=" + encodeURIComponent(q))).map((k) => el("option", { value: vor + k })));
    } catch (e) { /* Vorschläge sind verzichtbar */ }
  }
  function zeichneBeilagen() {
    const weiterhin = (brief.weiterAnhaenge || []).map((nr, i) => el("span", { class: "beilage" }, symbol("paperclip"), (brief.namen || [])[i] || "Anhang " + nr,
      el("button", { type: "button", "aria-label": "Entfernen", onclick: () => { brief.weiterAnhaenge.splice(i, 1); if (brief.namen) brief.namen.splice(i, 1); zeichneBeilagen(); } }, symbol("x"))));
    $("s-beilagen").replaceChildren(...weiterhin, ...dateien.map((f, i) => el("span", { class: "beilage" }, symbol("paperclip"), f.name, el("span", { class: "muted klein" }, groesse(f.size)),
      el("button", { type: "button", "aria-label": "Entfernen", onclick: () => { dateien.splice(i, 1); zeichneBeilagen(); } }, symbol("x")))));
  }
  $("s-datei").onchange = (e) => { dateien.push(...e.target.files); e.target.value = ""; zeichneBeilagen(); };
  form.addEventListener("dragover", (e) => { if (e.dataTransfer.types.includes("Files")) { e.preventDefault(); form.classList.add("zieht"); } });
  form.addEventListener("dragleave", () => form.classList.remove("zieht"));
  form.addEventListener("drop", (e) => { if (e.dataTransfer.files.length) { e.preventDefault(); dateien.push(...e.dataTransfer.files); zeichneBeilagen(); } form.classList.remove("zieht"); });
  $("s-mehr").onclick = () => { for (const z of form.querySelectorAll("[data-cc]")) z.hidden = false; $("s-cc").focus(); };
  $("schreiben-zu").onclick = async () => {
    if (dateien.length && !confirm("Angehängte Dateien werden im Entwurf nicht gespeichert. Trotzdem schließen?")) return;
    await merkeEntwurf(); form.hidden = true; if (ort.art === "entwuerfe") zeigeEntwuerfe();
  };
  $("s-weg").onclick = async () => {
    clearTimeout(merkUhr);
    if ($("s-text").value.trim() && !confirm("Entwurf verwerfen?")) return;
    form.hidden = true;
    if (entwurf) await api("entwuerfe/" + entwurf, undefined, "DELETE").catch(scheitert);
    if (ort.art === "entwuerfe") zeigeEntwuerfe();
  };
  // Wer „anbei“ schreibt und nichts anhängt, hat meist etwas vergessen. Der
  // zitierte Text der anderen Seite zählt nicht.
  const vomAnhang = /(^|[^\p{L}])(anbei|im anhang|angehängt|beigefügt|beiliegend|attached|attachment|enclosed)(?!\p{L})/iu;
  function anhangFehlt() {
    if (dateien.length || (brief.weiterAnhaenge || []).length) return false;
    const text = $("s-text").value.split(/\n(?=-- \n|-{5,} Weitergeleitete|Am .+ schrieb .+:\n>)/)[0];
    return vomAnhang.test(text.split("\n").filter((z) => !z.startsWith(">")).join("\n"));
  }

  // Gesendet wird erst nach ein paar Sekunden, so lange lässt es sich
  // zurücknehmen. Der Entwurf bleibt bis dahin gespeichert.
  const unterwegs = new Set();
  let sendet = false;
  form.onsubmit = async (e) => {
    e.preventDefault();
    if (sendet) return;
    if (!$("s-an").value.trim() && !$("s-cc").value.trim() && !$("s-bcc").value.trim()) { $("s-an").focus(); scheitert(new Error("Es fehlt ein Empfänger")); return; }
    if (!$("s-betreff").value.trim() && !confirm("Ohne Betreff senden?")) return;
    if (anhangFehlt() && !confirm("Im Text ist von einem Anhang die Rede, es hängt aber keiner an. Trotzdem senden?")) return;
    sendet = true;
    $("s-senden").disabled = true;
    await merkeEntwurf();
    const p = { brief: { ...lies(), namen: brief.namen, geheim: brief.geheim }, dateien, entwurf, titel: $("schreiben-titel").textContent };
    form.hidden = true; brief = null;
    sendet = false;
    $("s-senden").disabled = false;
    if (ort.art === "entwuerfe") zeigeEntwuerfe();
    const zurueck = () => { schreibe(p.brief, p.titel, p.entwurf); dateien = p.dateien; zeichneBeilagen(); };
    p.los = async () => {
      if (p.laeuft) return;
      p.laeuft = true;
      clearTimeout(p.uhr);
      melde("Wird gesendet", null, null, 60000);
      const f = new FormData();
      const { namen, geheim, ...b } = p.brief;
      f.append("brief", JSON.stringify(b)); f.append("entwurf", p.entwurf);
      for (const d of p.dateien) f.append("datei", d);
      try { await api("senden", f); melde("Gesendet"); if (ort.art === "entwuerfe") zeigeEntwuerfe(); } catch (x) { zurueck(); scheitert(x); }
      unterwegs.delete(p);
    };
    unterwegs.add(p);
    const s = Number(vorliebe("rueckruf")) || 0;
    if (!s) { p.los(); return; }
    p.uhr = setTimeout(p.los, s * 1000);
    melde("Wird in " + s + " Sekunden gesendet", "Rückgängig", () => { if (p.laeuft) return; clearTimeout(p.uhr); unterwegs.delete(p); zurueck(); }, s * 1000);
  };
  // Wer das Fenster vorher schließt, hat sich entschieden: sofort senden und
  // so lange nachfragen, bis die Mail draußen ist.
  window.addEventListener("beforeunload", (e) => { if (unterwegs.size) { e.preventDefault(); for (const p of unterwegs) p.los(); } });
  $("neu").onclick = neu;

  async function zeigeEntwuerfe() {
    try {
      const l = await api("entwuerfe");
      if (ort.art !== "entwuerfe") return;
      mails = []; gesamt = 0; auswahl.clear(); zeichneAuswahl();
      $("anzahl").textContent = l.length === 1 ? "1 Entwurf" : l.length + " Entwürfe";
      $("hinweise").hidden = true;
      liste.replaceChildren(...(l.length ? l.map((x) => el("div", { class: "zeile-mail", tabindex: "0", role: "option", onclick: () => schreibe(x.brief, "Entwurf", x.id), onkeydown: (e) => { if (e.key === "Enter") schreibe(x.brief, "Entwurf", x.id); } },
        el("span", { class: "wahlfeld" }), el("span", { class: "wer" }, x.brief.an || "(kein Empfänger)"), el("span", { class: "wann" }, wann(x.geaendert)),
        el("span", { class: "was" }, x.brief.betreff || "(ohne Betreff)"), el("span"), el("span", { class: "stelle" }, x.brief.text.slice(0, 150)))) : [el("div", { class: "lesen-leer" }, "Keine Entwürfe")]));
    } catch (e) { scheitert(e); }
  }

  // ---------- Bedienung ----------
  let tippUhr;
  $("suche").addEventListener("input", () => {
    if (ort.art === "entwuerfe") { location.hash = ""; }
    clearTimeout(tippUhr); tippUhr = setTimeout(() => suche(), 90);
  });
  $("suchform").onsubmit = (e) => { e.preventDefault(); clearTimeout(tippUhr); suche(); liste.focus(); };
  $("suche").addEventListener("keydown", (e) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && $("ki-suche")) { e.preventDefault(); frageKI(); }
    if (e.key === "Escape" && $("suche").value) { e.stopPropagation(); $("suche").value = ""; suche(); }
  });
  for (const c of document.querySelectorAll("[data-filter]")) c.onclick = () => {
    if (!filter.delete(c.dataset.filter)) filter.add(c.dataset.filter);
    c.classList.toggle("aktiv", filter.has(c.dataset.filter));
    c.setAttribute("aria-pressed", String(filter.has(c.dataset.filter)));
    suche();
  };
  $("sortierung").onclick = () => { relevanz = !relevanz; $("sortierung").textContent = relevanz ? "Relevanz" : "Datum"; suche(); };

  function gehe(schritt) {
    const i = mails.findIndex((m) => m.id === offen), z = mails[i < 0 ? 0 : i + schritt];
    if (!z) return;
    letzte = mails.indexOf(z);
    oeffne(z.id);
    $("m" + z.id)?.scrollIntoView({ block: "nearest" });
    if (letzte > mails.length - 10) weiter();
  }
  document.addEventListener("keydown", (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && form.contains(document.activeElement)) { e.preventDefault(); form.requestSubmit(); return; }
    if (e.target.closest("input:not([type=checkbox]), textarea, select, dialog")) return;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "a" && document.activeElement === liste) { e.preventDefault(); auswahl = new Set(mails.map((m) => m.id)); zeichneAuswahl(); return; }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const d = gelesenes && gelesenes.mail.id === offen ? gelesenes : null;
    const m = mails.find((x) => x.id === offen) || (d && d.mail);
    const tasten = {
      j: () => gehe(1), ArrowDown: () => gehe(1), k: () => gehe(-1), ArrowUp: () => gehe(-1), "/": () => $("suche").focus(), n: neu,
      r: () => d && antworte(d, false), a: () => d && antworte(d, true), f: () => d && leiteWeiter(d), e: () => wegMit("archiv"), v: () => wohin(ziele()),
      u: () => aktion(ziele(), "ungelesen"), s: () => m && aktion(ziele(), m.marken & STERN ? "ohnestern" : "stern"),
      x: () => { if (offen) { if (!auswahl.delete(offen)) auswahl.add(offen); zeichneAuswahl(); } },
      Delete: () => { const o = m && ordner.find((x) => x.id === m.ordner); wegMit(o && ["papierkorb", "spam"].includes(o.rolle) ? "loeschen" : "papierkorb"); },
      Escape: () => { if (auswahl.size) { auswahl.clear(); zeichneAuswahl(); } else leerUndZeichne(); },
    };
    const t = tasten[e.key.length === 1 ? e.key.toLowerCase() : e.key];
    if (t) { e.preventDefault(); t(); }
  });

  // Breite der Liste ziehen
  const setzeBreite = (b) => haupt.style.setProperty("--spalte", b + "px");
  try { const b = Number(localStorage.getItem("mailr.spalte")); if (b) setzeBreite(b); } catch (e) { /* ohne Speicher gilt die Vorgabe */ }
  $("spaltenkante").addEventListener("pointerdown", (e) => {
    const kante = e.target, x0 = e.clientX, b0 = $("spalte").getBoundingClientRect().width;
    let b = b0;
    e.preventDefault(); kante.setPointerCapture(e.pointerId);
    const zug = (ev) => { b = Math.max(280, b0 + ev.clientX - x0); setzeBreite(b); };
    const los = () => { kante.removeEventListener("pointermove", zug); try { localStorage.setItem("mailr.spalte", Math.round(b)); } catch (x) { /* egal */ } };
    kante.addEventListener("pointermove", zug); kante.addEventListener("pointerup", los, { once: true });
  });

  function ortwechsel() {
    const h = location.hash.slice(1);
    if (h.startsWith("mail/")) { // aus dem Kalender
      history.replaceState(null, "", "/");
      ort = { art: "eingaenge", ordner: 0 };
      zeichneOrdner(); suche(); oeffne(Number(h.slice(5)));
      return;
    }
    const vorher = ort.art + ort.ordner;
    ort = h === "entwuerfe" ? { art: "entwuerfe", ordner: 0 } : h.startsWith("ordner/") ? { art: "ordner", ordner: Number(h.slice(7)) } : { art: "eingaenge", ordner: 0 };
    if (vorher !== ort.art + ort.ordner) { if (document.activeElement !== $("suche")) $("suche").value = ""; leer(); }
    zeichneOrdner(); suche();
  }
  window.addEventListener("hashchange", ortwechsel);
  // Ein Klick auf „#“ ändert den Hash nicht immer
  $("ordner").addEventListener("click", (e) => { const a = e.target.closest("a"); if (a && a.getAttribute("href") === "#") { e.preventDefault(); $("suche").value = ""; if (location.hash) location.hash = ""; else suche(); } });

  leer();
  ladeOrdner().then(ortwechsel, scheitert);
  const quelle = new EventSource("/api/ereignisse");
  quelle.onmessage = () => { ladeOrdner().catch(() => {}); if (!laedt) suche(true); };
})();
