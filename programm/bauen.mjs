// Baut Mailr für Windows (Installer) und macOS (App). Läuft unter Linux mit
// Go, Node, makensis, rsvg-convert, unzip. Die Mac-App muss danach auf einem
// Mac signiert werden, siehe mac-fertig.sh.
import { downloadArtifact } from "@electron/get";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import * as ResEdit from "resedit";

const HIER = import.meta.dirname, QUELLE = path.join(HIER, ".."), FERTIG = path.join(HIER, "fertig");
const VERSION = JSON.parse(fs.readFileSync(path.join(HIER, "package.json"))).version;
const ELECTRON = JSON.parse(fs.readFileSync(path.join(HIER, "node_modules/electron/package.json"))).version;
const ZEICHEN = path.join(QUELLE, "web/statisch/zeichen.svg");
fs.rmSync(FERTIG, { recursive: true, force: true });
fs.mkdirSync(FERTIG, { recursive: true });

const png = (n, svg = ZEICHEN) => execFileSync("rsvg-convert", ["-w", String(n), "-h", String(n), svg], { maxBuffer: 1 << 26 });

// ICO und ICNS sind Behälter um PNG-Bilder.
function ico(groessen) {
  const bilder = groessen.map((n) => png(n)), kopf = Buffer.alloc(6 + 16 * bilder.length);
  kopf.writeUInt16LE(1, 2); kopf.writeUInt16LE(bilder.length, 4);
  let ab = kopf.length;
  bilder.forEach((b, i) => {
    const o = 6 + 16 * i;
    kopf[o] = kopf[o + 1] = groessen[i] % 256;
    kopf.writeUInt16LE(1, o + 4); kopf.writeUInt16LE(32, o + 6); kopf.writeUInt32LE(b.length, o + 8); kopf.writeUInt32LE(ab, o + 12);
    ab += b.length;
  });
  return Buffer.concat([kopf, ...bilder]);
}
function icns() {
  // Auf dem Mac haben Symbole rundum Luft.
  const svg = path.join(FERTIG, "mac.svg");
  fs.writeFileSync(svg, fs.readFileSync(ZEICHEN, "utf8").replace('viewBox="0 0 64 64"', 'viewBox="-7 -7 78 78"'));
  const teile = [["ic07", 128], ["ic08", 256], ["ic09", 512], ["ic10", 1024], ["ic11", 32], ["ic12", 64], ["ic13", 256], ["ic14", 512]].map(([t, n]) => {
    const b = png(n, svg), k = Buffer.alloc(8);
    k.write(t, 0, "latin1"); k.writeUInt32BE(b.length + 8, 4);
    return Buffer.concat([k, b]);
  });
  fs.rmSync(svg);
  const alles = Buffer.concat(teile), k = Buffer.alloc(8);
  k.write("icns", 0, "latin1"); k.writeUInt32BE(alles.length + 8, 4);
  return Buffer.concat([k, alles]);
}

function fuelle(resources, os, arch, name) {
  const app = path.join(resources, "app");
  fs.mkdirSync(app, { recursive: true });
  for (const d of ["haupt.js", "vorab.js", "einrichten.html", "einrichten.js"]) fs.copyFileSync(path.join(HIER, d), path.join(app, d));
  fs.copyFileSync(ZEICHEN, path.join(app, "zeichen.svg"));
  fs.writeFileSync(path.join(app, "package.json"), JSON.stringify({ name: "mailr", productName: "Mailr", version: VERSION, main: "haupt.js" }));
  fs.rmSync(path.join(resources, "default_app.asar"), { force: true });
  execFileSync("go", ["build", "-trimpath", "-ldflags", "-s -w -X main.version=v" + VERSION, "-o", path.join(resources, name), "."],
    { cwd: QUELLE, env: { ...process.env, CGO_ENABLED: "0", GOOS: os, GOARCH: arch }, stdio: "inherit" });
}
async function hole(platform, arch, wohin) {
  const zip = await downloadArtifact({ version: ELECTRON, platform, arch, artifactName: "electron" });
  fs.mkdirSync(wohin, { recursive: true });
  execFileSync("unzip", ["-q", zip, "-d", wohin]);
}

async function windows() {
  const o = path.join(FERTIG, "windows");
  await hole("win32", "x64", o);
  fuelle(path.join(o, "resources"), "windows", "amd64", "mailr-dienst.exe");
  const icoDatei = path.join(FERTIG, "mailr.ico");
  fs.writeFileSync(icoDatei, ico([16, 24, 32, 48, 64, 128, 256]));
  // Symbol und Name in die exe schreiben, sonst zeigt Windows Electron an.
  const exe = ResEdit.NtExecutable.from(fs.readFileSync(path.join(o, "electron.exe")), { ignoreCert: true });
  const res = ResEdit.NtExecutableResource.from(exe);
  const gruppe = ResEdit.Resource.IconGroupEntry.fromEntries(res.entries)[0];
  ResEdit.Resource.IconGroupEntry.replaceIconsForResource(res.entries, gruppe.id, gruppe.lang, ResEdit.Data.IconFile.from(fs.readFileSync(icoDatei)).icons.map((i) => i.data));
  const vi = ResEdit.Resource.VersionInfo.fromEntries(res.entries)[0], [a, b, c] = VERSION.split(".").map(Number), sprache = vi.getAllLanguagesForStringValues()[0];
  vi.setFileVersion(a, b, c, 0); vi.setProductVersion(a, b, c, 0);
  vi.setStringValues(sprache, { ProductName: "Mailr", FileDescription: "Mailr", CompanyName: "Dschonas04", InternalName: "Mailr", OriginalFilename: "Mailr.exe", LegalCopyright: "MIT" });
  vi.outputToResourceEntries(res.entries);
  res.outputResource(exe);
  fs.writeFileSync(path.join(o, "Mailr.exe"), Buffer.from(exe.generate()));
  fs.rmSync(path.join(o, "electron.exe"));
  execFileSync("makensis", ["-V2", `-DZIEL=${path.join(FERTIG, "Mailr-Setup.exe")}`, `-DQUELLE=${o}`, `-DICO=${icoDatei}`, `-DVERSION=${VERSION}`, path.join(HIER, "installer.nsi")], { stdio: "inherit" });
}

async function mac(arch) {
  const o = path.join(FERTIG, "mac-" + arch), neu = path.join(o, "Mailr.app"), inhalt = path.join(neu, "Contents");
  await hole("darwin", arch, o);
  fs.renameSync(path.join(o, "Electron.app"), neu);
  fuelle(path.join(inhalt, "Resources"), "darwin", arch === "x64" ? "amd64" : arch, "mailr-dienst");
  fs.writeFileSync(path.join(inhalt, "Resources", "electron.icns"), icns());
  const p = path.join(inhalt, "Info.plist");
  const setze = (s, k, v) => s.replace(new RegExp(`(<key>${k}</key>\\s*<string>)[^<]*`), "$1" + v);
  let s = fs.readFileSync(p, "utf8");
  for (const [k, v] of Object.entries({ CFBundleDisplayName: "Mailr", CFBundleName: "Mailr", CFBundleExecutable: "Mailr", CFBundleIdentifier: "de.jonasgroll.mailr",
    CFBundleShortVersionString: VERSION, CFBundleVersion: VERSION })) s = setze(s, k, v);
  fs.writeFileSync(p, s);
  fs.renameSync(path.join(inhalt, "MacOS/Electron"), path.join(inhalt, "MacOS/Mailr"));
  // Electron sucht seine Hilfsprogramme unter dem Namen der App.
  for (const zusatz of ["", " (GPU)", " (Plugin)", " (Renderer)"]) {
    const alt = path.join(inhalt, "Frameworks", `Electron Helper${zusatz}.app`), h = path.join(inhalt, "Frameworks", `Mailr Helper${zusatz}.app`);
    fs.renameSync(alt, h);
    fs.renameSync(path.join(h, "Contents/MacOS", `Electron Helper${zusatz}`), path.join(h, "Contents/MacOS", `Mailr Helper${zusatz}`));
    const hp = path.join(h, "Contents/Info.plist");
    let t = fs.readFileSync(hp, "utf8");
    for (const [k, v] of Object.entries({ CFBundleName: "Mailr Helper" + zusatz, CFBundleDisplayName: "Mailr Helper" + zusatz, CFBundleExecutable: "Mailr Helper" + zusatz })) t = setze(t, k, v);
    fs.writeFileSync(hp, t.replaceAll("com.github.Electron", "de.jonasgroll.mailr"));
  }
  execFileSync("tar", ["-czf", path.join(FERTIG, `Mailr-mac-${arch}.tar.gz`), "-C", o, "Mailr.app"]);
}

const nur = process.argv[2];
if (!nur || nur === "windows") await windows();
if (!nur || nur === "mac") await mac("arm64");
console.log(fs.readdirSync(FERTIG).join("\n"));
