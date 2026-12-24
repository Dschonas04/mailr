"use strict";
(function () {
  let konten = [], ordner = [], bearbeitet = 0, serverSelbst = false;
  const form = $("kontoform");
  const wann = (t) => t ? new Date(t * 1000).toLocaleDateString("de-DE") : "noch nie";
  const scheitert = (e) => alert(e.message);

  async function ladeKonten() {
    konten = await api("konten");
    $("kontenliste").replaceChildren(...konten.map(({ konto, stand }) => el("div", { class: "eintrag" },
      el("div", {}, el("strong", {}, konto.name), el("small", {}, [konto.adresse, ...konto.weitere.split("\n").filter((x) => x.trim())].join(", ") + ", " + konto.imapHost),
        el("small", { class: stand.fehler ? "schlecht" : "" }, stand.fehler || stand.text)),
      el("button", { type: "button", class: "klein", onclick: () => zeige(konto) }, "Bearbeiten"),
      el("button", { type: "button", class: "klein gefahr", onclick: async () => {
        if (!confirm("Postfach " + konto.name + " aus Mailr entfernen? Auf dem Mailserver bleibt alles erhalten.")) return;
        try { await api("konten/" + konto.id, undefined, "DELETE"); await alles(); } catch (e) { scheitert(e); }
      } }, "Entfernen"))));
    if (!konten.length && form.hidden) zeige(null);
  }

  function fuelle(k) {
    for (const f of form.elements) if (f.name && f.name !== "kennwort" && k[f.name] !== undefined) f.value = k[f.name];
  }
  function zeige(k) {
    form.reset();
    bearbeitet = k ? k.id : 0;
    serverSelbst = !!k;
    $("kontotitel").textContent = k ? "Postfach bearbeiten" : "Postfach hinzufügen";
    $("k-kennwort").placeholder = k ? "unverändert" : "";
    $("k-kennwort").required = !k;
    $("k-hinweis").hidden = $("k-fehler").hidden = true;
    if (k) fuelle(k);
    form.hidden = false;
    $("k-adresse").focus();
  }
  $("konto-neu").onclick = () => zeige(null);
  $("k-abbruch").onclick = () => { form.hidden = true; };
  $("k-server").addEventListener("input", () => { serverSelbst = true; });
  $("k-adresse").addEventListener("change", async () => {
    if (serverSelbst || !$("k-adresse").value.includes("@")) return;
    try {
      const v = await api("konten/vorschlag?adresse=" + encodeURIComponent($("k-adresse").value));
      const { imapHost, imapPort, imapTls, smtpHost, smtpPort, smtpTls, nutzer } = v.konto;
      fuelle({ imapHost, imapPort, imapTls, smtpHost, smtpPort, smtpTls, nutzer });
      $("k-hinweis").textContent = v.hinweis;
      $("k-hinweis").hidden = !v.hinweis;
    } catch (e) { scheitert(e); }
  });
  form.onsubmit = async (e) => {
    e.preventDefault();
    const k = { id: bearbeitet };
    for (const f of form.elements) if (f.name) k[f.name] = f.type === "number" ? Number(f.value) : f.value;
    const knopf = form.querySelector("[type=submit]");
    knopf.disabled = true; knopf.textContent = "Verbindung wird geprüft";
    $("k-fehler").hidden = true;
    try { await api("konten", k); form.hidden = true; await alles(); } catch (x) {
      $("k-fehler").textContent = x.message; $("k-fehler").hidden = false;
      if (!/Anmeldung|Passwort/.test(x.message)) $("k-server").open = true;
    }
    knopf.disabled = false; knopf.textContent = "Prüfen und speichern";
  };

  async function ladeRegeln() {
    const d = await api("ordner");
    ordner = d.ordner;
    const mehrere = d.konten.length > 1;
    const name = (o) => (mehrere ? d.konten.find((k) => k.id === o.konto).name + ": " : "") + (o.rolle === "eingang" ? "Eingang" : o.name);
    $("r-ordner").replaceChildren(el("option", { value: "" }, "nicht verschieben"), ...ordner.map((o) => el("option", { value: o.id }, name(o))));
    const regeln = await api("regeln");
    $("regelliste").replaceChildren(...regeln.map((r) => {
      const o = ordner.find((x) => x.id === r.ordner);
      const tut = [o && "nach " + name(o), r.gelesen && "gelesen", r.stern && "Stern"].filter(Boolean).join(", ");
      return el("div", { class: "eintrag" }, el("div", {}, el("strong", {}, r.name), el("small", {}, r.suche + ": " + tut)),
        el("button", { type: "button", class: "klein", title: "Auf Mails anwenden, die schon im Eingang liegen", onclick: async (e) => {
          e.target.disabled = true;
          try { const x = await api("regeln/" + r.id + "/anwenden", {}); e.target.textContent = x.anzahl + " einsortiert"; } catch (x) { scheitert(x); e.target.disabled = false; }
        } }, "Jetzt anwenden"),
        el("button", { type: "button", class: "klein gefahr", onclick: async () => {
          try { await api("regeln/" + r.id, undefined, "DELETE"); await ladeRegeln(); } catch (x) { scheitert(x); }
        } }, "Löschen"));
    }));
  }
  $("regelform").onsubmit = async (e) => {
    e.preventDefault();
    try {
      await api("regeln", { name: $("r-name").value, suche: $("r-suche").value, ordner: Number($("r-ordner").value) || null,
        gelesen: $("r-gelesen").checked, stern: $("r-stern").checked });
      e.target.reset(); await ladeRegeln();
    } catch (x) { scheitert(x); }
  };

  async function ladeZugaenge() {
    const z = await api("zugaenge");
    $("zugangsliste").replaceChildren(...z.map((x) => el("div", { class: "eintrag" },
      el("div", {}, el("strong", {}, x.name), el("small", {}, (x.sortieren ? "lesen und sortieren" : "nur lesen") + ", zuletzt benutzt: " + wann(x.benutzt))),
      el("button", { type: "button", class: "klein gefahr", onclick: async () => {
        try { await api("zugaenge/" + x.id, undefined, "DELETE"); await ladeZugaenge(); } catch (e) { scheitert(e); }
      } }, "Sperren"))));
  }
  $("zugangform").onsubmit = async (e) => {
    e.preventDefault();
    try {
      const { schluessel } = await api("zugaenge", { name: $("z-name").value, sortieren: $("z-sortieren").checked });
      $("z-befehl").textContent = `claude mcp add --transport http --scope user mailr ${location.origin}/mcp --header "Authorization: Bearer ${schluessel}"`;
      $("z-neu").hidden = false;
      await ladeZugaenge();
    } catch (x) { scheitert(x); }
  };
  $("z-kopieren").onclick = () => navigator.clipboard.writeText($("z-befehl").textContent).then(() => { $("z-kopieren").textContent = "Kopiert"; }, scheitert);

  $("x-rueckruf").value = vorliebe("rueckruf");
  $("x-rueckruf").onchange = (e) => vorliebe("rueckruf", e.target.value);
  $("x-konfetti").checked = vorliebe("konfetti") === "1";
  $("x-konfetti").onchange = (e) => vorliebe("konfetti", e.target.checked ? "1" : "0");

  const alles = () => Promise.all([ladeKonten(), ladeRegeln(), ladeZugaenge()]).catch(scheitert);
  alles();
  new EventSource("/api/ereignisse").onmessage = () => { ladeKonten().catch(() => {}); };
})();
