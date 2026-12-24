// Spielt das installierte Programm durch: Einrichtung, lokaler Betrieb, Schutz,
// zweiter Start. Aufruf: node probe.mjs <Pfad zu Mailr>
import assert from "node:assert/strict";
import { _electron } from "playwright-core";

const args = process.platform === "darwin" ? ["--use-mock-keychain"] : [];
const start = async () => {
  const a = await _electron.launch({ executablePath: process.argv[2], args, timeout: 60000 });
  return [a, await a.firstWindow()];
};
const schritt = (t) => console.log("ok", t);

let [a, w] = await start();
await w.waitForSelector("#form");
await w.screenshot({ path: "bild-einrichtung.png" });
schritt("Einrichtung erscheint beim ersten Start");
await w.click("button[type=submit]");
await w.waitForURL(/127\.0\.0\.1/, { timeout: 30000 });
await w.waitForSelector("text=Noch kein Postfach");
await w.screenshot({ path: "bild-post.png" });
schritt("Dienst startet, Oberfläche ist da");
assert.equal(await w.evaluate(() => typeof window.mailr), "undefined");
const wo = new URL(w.url()).origin;
assert.equal((await fetch(wo + "/api/ordner")).status, 403);
schritt("andere Programme kommen nicht an die Post");
await w.goto(wo + "/einstellungen");
assert.equal(await w.locator("nav >> text=Anmeldung").count(), 0);
const vorher = a.windows().length;
await a.evaluate(({ shell }) => { shell.openExternal = async () => {}; });
await w.evaluate(() => window.open("/api/konten", "_blank"));
await w.waitForTimeout(500);
assert.equal(a.windows().length, vorher);
schritt("fremde Fenster bleiben zu");
await a.close();
let zu = false;
for (let i = 0; i < 40 && !zu; i++) {
  zu = await fetch(wo + "/healthz").then(() => false, () => true);
  if (!zu) await new Promise((ok) => setTimeout(ok, 250));
}
assert.ok(zu, "der Dienst läuft nach dem Beenden weiter");
schritt("Dienst endet mit dem Programm");
[a, w] = await start();
await w.waitForSelector("text=Noch kein Postfach", { timeout: 30000 });
assert.equal(new URL(w.url()).origin, wo);
await a.close();
schritt("zweiter Start ohne Einrichtung, gleiche Adresse");
