// Mailr als Programm für Windows und macOS. Zwei Betriebsarten:
// "lokal" startet das mitgelieferte Go-Programm, die Post liegt auf diesem
// Rechner. "server" ist ein Fenster auf ein Mailr, das woanders läuft.
const { app, BrowserWindow, Menu, Notification, dialog, ipcMain, safeStorage, session, shell } = require("electron");
const { spawn } = require("child_process");
const crypto = require("crypto");
const fs = require("fs");
const path = require("path");

app.setName("Mailr");
if (process.platform === "win32") app.setAppUserModelId("de.jonasgroll.mailr");
const ordner = () => app.getPath("userData");
const datei = () => path.join(ordner(), "einstellungen.json");
const SEITE = path.join(__dirname, "einrichten.html");

function lies() { try { return JSON.parse(fs.readFileSync(datei(), "utf8")) || {}; } catch { return {}; } }
function aendere(neu) {
  const alle = { ...lies(), ...neu };
  fs.mkdirSync(ordner(), { recursive: true });
  fs.writeFileSync(datei() + ".neu", JSON.stringify(alle, null, 2), { mode: 0o600 });
  fs.renameSync(datei() + ".neu", datei());
  return alle;
}

let fenster = null, dienst = null, ziel = "", ungelesen = null, beendet = false;

// ---------- Das Go-Programm ----------

// Der Schlüssel für die Postfach-Passwörter liegt im Schlüsselbund (macOS)
// oder unter DPAPI (Windows), nicht neben der Datenbank.
function schluessel() {
  const e = lies();
  if (e.schluessel) return safeStorage.decryptString(Buffer.from(e.schluessel, "base64"));
  if (fs.existsSync(path.join(ordner(), "daten", "schluessel"))) return "";
  if (!safeStorage.isEncryptionAvailable()) return ""; // Mailr legt dann selbst einen an
  const neu = crypto.randomBytes(32).toString("hex");
  aendere({ schluessel: safeStorage.encryptString(neu).toString("base64") });
  return neu;
}

function starteDienst(port) {
  const e = lies();
  const token = crypto.randomBytes(32).toString("hex");
  const programm = path.join(process.resourcesPath, process.platform === "win32" ? "mailr-dienst.exe" : "mailr-dienst");
  const umgebung = { ...process.env, MAILR_LOKAL_TOKEN: token, MAILR_DATEN: path.join(ordner(), "daten"), MAILR_PORT: String(port),
    MAILR_SCHLUESSEL: schluessel(), MAILR_KI_ADRESSE: e.kiAdresse || "", MAILR_KI_MODELL: e.kiModell || "" };
  return new Promise((ok, nein) => {
    const p = spawn(process.env.MAILR_DIENST || programm, ["-lokal"], { env: umgebung, stdio: ["pipe", "pipe", "pipe"], windowsHide: true });
    let aus = "", letztes = "", bereit = false;
    p.stdin.on("error", () => {});
    p.stderr.on("data", (d) => { letztes = (letztes + d).slice(-2000); });
    p.stdout.on("data", (d) => {
      aus += d;
      const m = aus.match(/MAILR-BEREIT (\d+)/);
      if (m && !bereit) {
        bereit = true;
        dienst = p;
        const wo = "http://127.0.0.1:" + m[1];
        // Nur das eigene Fenster kennt den Schlüssel, und er geht nur an diese Adresse.
        session.defaultSession.webRequest.onBeforeSendHeaders({ urls: [wo + "/*"] }, (a, weiter) => {
          // Eine fremde Seite in einem Fenster bekäme den Schlüssel nicht mit.
          const oben = a.webContents ? herkunft(a.webContents.getURL()) : wo;
          const eigen = a.resourceType === "mainFrame" || oben === wo;
          weiter({ requestHeaders: eigen ? { ...a.requestHeaders, "X-Mailr-Lokal": token } : a.requestHeaders });
        });
        ok({ wo, port: Number(m[1]) });
      }
    });
    p.on("error", nein);
    p.on("exit", (code) => {
      if (!bereit) return nein(new Error(letztes.trim().split("\n").pop() || "Ende mit Code " + code));
      if (dienst === p) { dienst = null; if (!beendet) { dialog.showErrorBox("Mailr", "Der Maildienst ist abgestürzt.\n\n" + letztes.slice(-600)); app.quit(); } }
    });
  });
}

// Die Eingabe zu schließen ist das Zeichen zum Beenden: der Dienst sichert
// dann noch den Suchindex. Auf Windows gäbe es dafür kein Signal.
function beendeDienst() {
  const p = dienst;
  dienst = null;
  if (!p) return Promise.resolve();
  return new Promise((ok) => {
    const uhr = setTimeout(() => { p.kill(); ok(); }, 15000);
    p.on("exit", () => { clearTimeout(uhr); ok(); });
    p.stdin.end();
  });
}

// ---------- Fenster ----------

const herkunft = (u) => { try { return new URL(u).origin; } catch { return ""; } };

function hinaus(u) { if (/^(https?|mailto):/i.test(u)) shell.openExternal(u); }

// Nur der Quelltext einer Mail öffnet ein eigenes Fenster, alles andere der Browser.
const istQuelltext = (u) => { try { const x = new URL(u); return !!ziel && x.origin === herkunft(ziel) && /^\/api\/mail\/\d+\/quelle$/.test(x.pathname); } catch { return false; } };

// Gilt für jedes Fenster, auch für solche, die eine Seite selbst öffnet.
app.on("web-contents-created", (_e, c) => {
  c.setWindowOpenHandler(({ url }) => {
    if (istQuelltext(url)) return { action: "allow", overrideBrowserWindowOptions: { autoHideMenuBar: true, webPreferences: { preload: undefined, sandbox: true, contextIsolation: true, nodeIntegration: false } } };
    hinaus(url);
    return { action: "deny" };
  });
  const pruefe = (ev, u) => {
    const haupt = fenster && c === fenster.webContents;
    if (haupt && ziel && herkunft(u) === herkunft(ziel)) return;
    // Mit Server führt die Anmeldung zum Anbieter und zurück.
    if (haupt && lies().modus === "server" && u.startsWith("https:")) return;
    ev.preventDefault();
    if (haupt) hinaus(u);
  };
  c.on("will-navigate", pruefe);
  c.on("will-redirect", (ev, u) => { if (ev.isMainFrame !== false) pruefe(ev, u); });
  c.on("will-attach-webview", (ev) => ev.preventDefault());
});

function neuesFenster() {
  const e = lies().fenster || {};
  fenster = new BrowserWindow({ width: e.width || 1320, height: e.height || 860, x: e.x, y: e.y, minWidth: 420, minHeight: 420, title: "Mailr",
    backgroundColor: "#f7f7f6", autoHideMenuBar: true, webPreferences: { preload: path.join(__dirname, "vorab.js"), contextIsolation: true, sandbox: true, nodeIntegration: false, spellcheck: true } });
  const w = fenster;
  w.on("close", () => aendere({ fenster: w.getNormalBounds() }));
  w.on("closed", () => { fenster = null; });
  w.webContents.on("did-fail-load", (_e, code, text, u, haupt) => {
    if (haupt && code !== -3) einrichtung(herkunft(u) + " ist nicht erreichbar (" + text + ")");
  });
  w.webContents.on("context-menu", (_e, p) => {
    const v = [];
    for (const s of p.dictionarySuggestions.slice(0, 4)) v.push({ label: s, click: () => w.webContents.replaceMisspelling(s) });
    if (v.length) v.push({ type: "separator" });
    if (p.linkURL) v.push({ label: "Link im Browser öffnen", click: () => hinaus(p.linkURL) });
    if (p.isEditable) v.push({ role: "cut", label: "Ausschneiden" });
    if (p.selectionText) v.push({ role: "copy", label: "Kopieren" });
    if (p.isEditable) v.push({ role: "paste", label: "Einfügen" });
    if (v.length) Menu.buildFromTemplate(v).popup();
  });
  // Der Seitentitel nennt die ungelesenen Mails: „(3) Mailr“
  w.on("page-title-updated", (_e, titel) => {
    if (herkunft(w.webContents.getURL()) !== herkunft(ziel)) return;
    const n = Number((titel.match(/^\((\d+)\)/) || [0, 0])[1]);
    app.setBadgeCount(n);
    if (ungelesen !== null && n > ungelesen && !w.isFocused() && Notification.isSupported()) {
      const m = new Notification({ title: "Neue Mail", body: n === 1 ? "1 ungelesene Mail" : n + " ungelesene Mails" });
      m.on("click", () => { if (fenster) { fenster.show(); fenster.focus(); } });
      m.show();
    }
    ungelesen = n;
  });
  return w;
}

function einrichtung(fehler) {
  ungelesen = null;
  (fenster || neuesFenster()).loadFile(SEITE, { query: fehler ? { fehler } : {} });
}

async function oeffne() {
  const e = lies();
  if (e.modus === "server" && e.adresse) {
    await beendeDienst();
    ziel = e.adresse;
  } else if (e.modus === "lokal") {
    if (!dienst) {
      let d;
      // Derselbe Port wie zuletzt: KI-Zugänge merken sich die Adresse.
      try { d = await starteDienst(e.port || 8460); } catch (x) {
        if (!/address already in use|Only one usage|bind/i.test(x.message)) throw x;
        d = await starteDienst(0);
      }
      aendere({ port: d.port });
      ziel = d.wo;
    }
  } else return einrichtung();
  ungelesen = null;
  await (fenster || neuesFenster()).loadURL(ziel).catch(() => {}); // did-fail-load zeigt den Fehler
}
const oeffneSicher = () => oeffne().catch((x) => einrichtung("Mailr konnte nicht starten: " + x.message));

// ---------- Einrichtung ----------

// Diese Aufrufe gehören nur der mitgelieferten Seite, nie einem Server.
function nurEinrichtung(name, f) {
  ipcMain.handle(name, (ev, ...a) => {
    const u = ev.senderFrame && ev.senderFrame.url;
    if (!u || !u.startsWith("file:") || decodeURIComponent(new URL(u).pathname).split("/").pop() !== "einrichten.html") throw new Error("nicht erlaubt");
    return f(...a);
  });
}
nurEinrichtung("lesen", () => { const { modus, adresse, kiAdresse, kiModell } = lies(); return { modus, adresse, kiAdresse, kiModell }; });
nurEinrichtung("speichern", async (e) => {
  const text = (s) => String(s || "").trim();
  if (e.modus === "server") {
    let u;
    try { u = new URL(/^https?:\/\//i.test(text(e.adresse)) ? text(e.adresse) : "https://" + text(e.adresse)); } catch { throw new Error("Die Adresse ist nicht gültig"); }
    if (u.protocol !== "https:" && !["127.0.0.1", "localhost"].includes(u.hostname)) throw new Error("Die Adresse muss mit https:// beginnen");
    aendere({ modus: "server", adresse: u.origin });
  } else {
    await beendeDienst(); // neue Einstellungen gelten erst nach einem Neustart des Dienstes
    aendere({ modus: "lokal", kiAdresse: text(e.kiAdresse), kiModell: text(e.kiModell) });
  }
  setImmediate(oeffneSicher);
});

// ---------- Programm ----------

function menue() {
  const mac = process.platform === "darwin";
  Menu.setApplicationMenu(Menu.buildFromTemplate([
    { label: "Mailr", submenu: [...(mac ? [{ role: "about", label: "Über Mailr" }, { type: "separator" }] : []),
      { label: "Betriebsart ändern …", click: () => einrichtung() }, { type: "separator" },
      ...(mac ? [{ role: "hide", label: "Ausblenden" }] : []), { role: "quit", label: "Beenden" }] },
    { label: "Bearbeiten", submenu: [{ role: "undo", label: "Rückgängig" }, { role: "redo", label: "Wiederholen" }, { type: "separator" }, { role: "cut", label: "Ausschneiden" },
      { role: "copy", label: "Kopieren" }, { role: "paste", label: "Einfügen" }, { role: "selectAll", label: "Alles auswählen" }] },
    { label: "Ansicht", submenu: [{ role: "reload", label: "Neu laden" }, { type: "separator" }, { role: "resetZoom", label: "Normale Größe" }, { role: "zoomIn", label: "Größer" },
      { role: "zoomOut", label: "Kleiner" }, { role: "togglefullscreen", label: "Vollbild" }] },
    { label: "Fenster", submenu: [{ role: "minimize", label: "Minimieren" }, { role: "close", label: "Schließen" }] },
  ]));
}

if (!app.requestSingleInstanceLock()) app.quit();
else {
  app.on("second-instance", () => { if (!fenster) oeffneSicher(); else { if (fenster.isMinimized()) fenster.restore(); fenster.focus(); } });
  app.whenReady().then(() => {
    session.defaultSession.setPermissionRequestHandler((_w, recht, antwort) => antwort(["clipboard-sanitized-write", "notifications"].includes(recht)));
    menue();
    oeffneSicher();
  });
  app.on("activate", () => { if (!fenster) oeffneSicher(); });
  app.on("window-all-closed", () => { if (process.platform !== "darwin") app.quit(); });
  app.on("before-quit", (ev) => {
    beendet = true;
    if (dienst) { ev.preventDefault(); beendeDienst().then(() => app.quit()); }
  });
}
