<p align="center"><img src="docs/logo.svg" width="76" alt=""></p>
<h1 align="center">Mailr</h1>
<p align="center">E-Mail auf dem eigenen Server oder ganz ohne: schnelle Suche, drei Spalten, Zugang für KI-Assistenten.</p>
<p align="center"><a href="README.md">English</a> · Deutsch</p>

<p align="center">
<a href="https://github.com/Dschonas04/mailr/releases/latest"><img src="https://img.shields.io/github/v/release/Dschonas04/mailr?style=flat-square" alt="Release"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue?style=flat-square" alt="License: MIT"></a>
<a href="https://github.com/Dschonas04/mailr/pkgs/container/mailr"><img src="https://img.shields.io/badge/ghcr.io-dschonas04%2Fmailr-2496ED?style=flat-square&logo=docker&logoColor=white" alt="Container image"></a>
<img src="https://img.shields.io/badge/platforms-Web%20%7C%20Windows%20%7C%20macOS-555?style=flat-square" alt="Platforms">
</p>

<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/bilder/postfach-dunkel.png">
<img alt="Mailr mit Ordnern, Mailliste und geöffneter Mail" src="docs/bilder/postfach-hell.png">
</picture>

Mailr verwaltet mehrere IMAP-Postfächer im Browser, als Programm für Windows und als App für den Mac. Es ist ein Go-Programm mit SQLite und braucht keine weiteren Dienste. Version 0.3 ist neu: bitte erst mit einem Postfach ausprobieren, dessen Mails auch auf dem Mailserver liegen.

- Drei Spalten wie in Thunderbird: Ordner, Liste, Mail. Tastenkürzel, Ziehen und Ablegen, Rückgängig nach dem Verschieben
- Neue Mails kommen per IMAP IDLE, alle anderen Ordner werden alle 5 Minuten verglichen
- Antworten, Weiterleiten, Anhänge, Signatur, Entwürfe, Adressvorschläge aus der eigenen Post
- Mehrere Absenderadressen je Postfach, Antworten gehen von der angeschriebenen Adresse aus
- Senden ein paar Sekunden lang rückgängig machen, Nachfrage bei vergessenem Anhang
- Knopf zum Abbestellen von Newslettern, Zählpixel werden blockiert und gezählt
- Kalender: Einladungen aus Mails stehen von selbst darin, Antwort mit Zusagen, Vielleicht oder Absagen; Monat, Woche und Liste, Erinnerungen, Abo fürs Handy
- Aus einem Datum im Text einer Mail wird mit einem Klick ein Termin
- OpenPGP: verschlüsseln, unterschreiben, entschlüsseln und prüfen, passend zu GnuPG und Thunderbird
- Regeln: eine Suche und ein Zielordner
- Auswertung der eigenen Post und Konfetti, wenn der Eingang leer ist
- Bilder von fremden Servern lädt Mailr erst nach einem Klick, Skripte in Mails nie
- Anmeldung über Keycloak oder eigene Konten; jede Person sieht nur ihre Postfächer

## Ausprobieren

    go run . -demo

Startet mit Beispielmails auf http://127.0.0.1:8460, ohne echtes Postfach.

## Windows und Mac

`Mailr-Setup.exe` und `Mailr-mac-arm64.dmg` liegen beim Release. Beim ersten Start fragt Mailr, wo die Post liegen soll:

- Auf diesem Rechner: ohne Server. Mails, Suche und Regeln laufen hier, solange Mailr offen ist. Der Schlüssel für die Passwörter liegt im Schlüsselbund (Mac) oder unter DPAPI (Windows).
- Auf dem Mailr-Server: ein eigenes Fenster auf das Mailr im Browser, überall derselbe Stand.

Umstellen geht im Menü Mailr, Betriebsart ändern. Die Programme sind ohne Entwicklerkonto signiert. Windows und macOS warnen deshalb beim ersten Öffnen; auf dem Mac: Systemeinstellungen, Datenschutz & Sicherheit, Dennoch öffnen.

Selbst bauen unter Linux: `cd programm && npm ci && node bauen.mjs`, danach auf einem Mac `mac-fertig.sh`.

## Betreiben

    curl -O https://raw.githubusercontent.com/Dschonas04/mailr/main/docker-compose.yml
    docker compose up -d
    docker compose logs mailr    # Link zum Anlegen des ersten Kontos

Das Image `ghcr.io/dschonas04/mailr` gibt es für amd64 und arm64. Einstellungen kommen in eine `.env` daneben, Vorlage: [.env.beispiel](.env.beispiel). Aus dem Quelltext baut `docker compose up -d --build` mit `build: .` statt `image:`.

Davor gehört ein Proxy mit TLS. Postfächer kommen unter Einstellungen dazu. Gmail und iCloud verlangen ein App-Passwort. Konten, die nur OAuth zulassen (Microsoft 365), gehen noch nicht.

| Variable | Bedeutung |
|---|---|
| `MAILR_PORT` | Vorgabe 8460 |
| `MAILR_DATEN` | Ordner für Datenbank, Index und Originale |
| `MAILR_SCHLUESSEL` | 64 Hexzeichen, verschlüsselt die Postfach-Passwörter (AES-256-GCM) |
| `MAILR_KI_ADRESSE`, `MAILR_KI_MODELL`, `MAILR_KI_SCHLUESSEL` | Sprachmodell mit OpenAI-Schnittstelle, z. B. llama-server |
| `MAILR_SSO_AUS=1` | Notaus der Anmeldung, falls man sich ausgesperrt hat |

Mails liegen unverschlüsselt im Datenordner.

## Kalender

![Monatsansicht mit Terminen und Feiertagen](docs/bilder/kalender.png)

Mailr liest die ICS-Dateien in deinen Mails, außer im Spam. Eine Einladung bleibt offen, bis du antwortest, erst danach erinnert Mailr daran. Verlegen oder absagen kann einen Termin nur sein Absender oder Organisator. Wiederkehrende Termine behalten ihre Uhrzeit auch in der Sommerzeit. Feiertage sind die bundesweiten.

Unter Einstellungen erstellt Mailr eine geheime Adresse, die Handys und andere Kalender abonnieren können. CalDAV gibt es nicht: Änderungen am Handy kommen nicht zurück.

## Verschlüsselung

Unter Einstellungen einen OpenPGP-Schlüssel anlegen oder den eigenen einlesen. Das Schloss im Schreibfenster erscheint, wenn die Absenderadresse einen Schlüssel hat, und geht, wenn für alle Empfänger einer da ist. Bringt eine Mail den Schlüssel ihres Absenders mit, bietet Mailr an, ihn zu übernehmen. Vergleiche den Fingerabdruck am Telefon, bevor du dich darauf verlässt.

- Geheime Schlüssel liegen mit `MAILR_SCHLUESSEL` verschlüsselt in der Datenbank. Entschlüsselt wird auf dem Server, wer ihn betreibt, kann also mitlesen. Auf dem eigenen Rechner bist das nur du.
- Absender, Empfänger und Zeit bleiben sichtbar, der Betreff ist verschlüsselt. Entwürfe liegen unverschlüsselt.
- Suche und KI-Zugang sehen von verschlüsselten Mails nur den Kopf. Termine daraus heißen im KI-Zugang und im Kalender-Abo nur „Beschäftigt“.
- S/MIME gibt es nicht.

## Suchen

![Suche nach rechnugn~ findet Rechnung](docs/bilder/suche.png)

Alle Teile müssen zutreffen. Groß und klein, Akzente und die Schreibweise der Umlaute sind egal.

| Eingabe | findet |
|---|---|
| `rech` | Wörter, die so anfangen |
| `"offene rechnung"` | die Wörter in dieser Folge |
| `monitor ODER bildschirm` | eines von beiden |
| `-newsletter` | Mails ohne das Wort |
| `*nummer` | auch mitten im Wort |
| `rechnugn~` | trotz Tippfehler |
| `=rechnung` | genau dieses Wort |
| `von:` `an:` `betreff:` `text:` `datei:` | nur in diesem Teil |
| `nach:2026-09-01` `vor:1.10.2026` `am:2026-09` `am:heute` `nach:7t` | Zeitraum, `nach:` einschließlich |
| `ist:ungelesen` `ist:markiert` `ist:beantwortet` `hat:anhang` `groesser:5mb` | Zustand |
| `in:rechnungen` `konto:arbeit` | Ordner, Postfach |

Kommt ein Wort nirgends vor, sucht Mailr mitten in Wörtern und dann nach ähnlichen und sagt das dazu. Spam und Papierkorb werden nur mit `in:spam` und `in:papierkorb` durchsucht.

### Wie die Suche arbeitet

Das Paket `suche` hält einen umgekehrten Index im Arbeitsspeicher: zu jedem Wort die Liste der Mails, als Abstände gepackt. Zwei Superindizes liegen darüber:

1. Über dem sortierten Wörterbuch steht jedes 64. Wort. Ein Wortanfang wird darin gesucht, danach sind höchstens 64 Wörter zu prüfen.
2. Über jeder Trefferliste steht je Block von 128 Mails die letzte Nummer und in welchen Feldern das Wort vorkommt. Beim Schneiden zweier Listen beginnt die Suche beim seltensten Wort und überspringt in den anderen ganze Blöcke, ohne sie zu entpacken.

Tippfehler und Wortteile laufen über einen Index aus Dreiergruppen von Buchstaben. Ein Abzug des Index liegt neben der Datenbank; fehlt er oder ist er beschädigt, baut Mailr ihn neu auf.

Gemessen mit 200.000 erzeugten Mails auf 4 Kernen einer virtuellen Maschine (`go test -bench . ./suche`):

| Suche | Treffer | Dauer |
|---|---|---|
| seltenes Wort | 40 | 5 µs |
| Wortfolge | 40 | 13 µs |
| Tippfehler | 40 | 0,6 ms |
| häufiges Wort | 92.487 | 10 ms |
| Wortanfang, der in fast jeder Mail steht | 196.313 | 72 ms |

## In Zahlen

![Seite mit empfangenen und gesendeten Mails, Uhrzeiten, Wochentagen und häufigsten Absendern](docs/bilder/zahlen.png)

Ausgewertet wird nur in Mailr selbst.

## KI-Zugang (MCP)

Unter Einstellungen, KI-Zugang einen Schlüssel erstellen. Der Befehl für Claude Code steht dann dort. Adresse: `/mcp` (Streamable HTTP).

| Zugang | Werkzeuge |
|---|---|
| lesen | `mails_suchen`, `mail_lesen`, `ordner_liste`, `absender_zaehlen`, `regeln_liste`, `termine_liste` |
| lesen und sortieren | dazu `mails_verschieben`, `mails_markieren`, `regel_anlegen`, `entwurf_anlegen` |

Senden, Löschen und Verschieben in Papierkorb oder Spam gibt es für Assistenten nicht: eine Mail kann Anweisungen enthalten, die ein Modell befolgt.

## Tests

    go test -race ./...
    go test -fuzz FuzzNachricht .
    go test -fuzz FuzzLies ./suche

Die Suche wird mit zufälligen Anfragen gegen eine einfache Suche ohne Index verglichen. Abgleich, Verschieben und Senden laufen gegen einen IMAP- und SMTP-Server im selben Prozess.

## Mitmachen

Fehler und Wünsche gern als [Issue](https://github.com/Dschonas04/mailr/issues), Sicherheitslücken [vertraulich](SECURITY.md). Vor einem Pull Request bitte [CONTRIBUTING.md](CONTRIBUTING.md) lesen.

## Lizenz

MIT. Symbole von [Lucide](https://lucide.dev) (ISC).
