# Mailr

E-Mail für mehrere IMAP-Postfächer: im Browser, als Programm für Windows und als App für den Mac. Ein Go-Programm mit SQLite, ohne weitere Dienste.

- Drei Spalten wie in Thunderbird: Ordner, Liste, Mail. Tastenkürzel, Ziehen und Ablegen, Rückgängig nach dem Verschieben
- Neue Mails kommen per IMAP IDLE, alle anderen Ordner werden alle 5 Minuten verglichen
- Antworten, Weiterleiten, Anhänge, Signatur, Entwürfe, Adressvorschläge aus der eigenen Post
- Regeln: eine Suche und ein Zielordner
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

    cp .env.beispiel .env
    docker compose up -d
    docker compose logs mailr    # Link zum Anlegen des ersten Kontos

Davor gehört ein Proxy mit TLS. Postfächer kommen unter Einstellungen dazu. Gmail und iCloud verlangen ein App-Passwort. Konten, die nur OAuth zulassen (Microsoft 365), gehen noch nicht.

| Variable | Bedeutung |
|---|---|
| `MAILR_PORT` | Vorgabe 8460 |
| `MAILR_DATEN` | Ordner für Datenbank, Index und Originale |
| `MAILR_SCHLUESSEL` | 64 Hexzeichen, verschlüsselt die Postfach-Passwörter (AES-256-GCM) |
| `MAILR_KI_ADRESSE`, `MAILR_KI_MODELL`, `MAILR_KI_SCHLUESSEL` | Sprachmodell mit OpenAI-Schnittstelle, z. B. llama-server |
| `MAILR_SSO_AUS=1` | Notaus der Anmeldung, falls man sich ausgesperrt hat |

Mails liegen unverschlüsselt im Datenordner.

## Suchen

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

## KI-Zugang (MCP)

Unter Einstellungen, KI-Zugang einen Schlüssel erstellen. Der Befehl für Claude Code steht dann dort. Adresse: `/mcp` (Streamable HTTP).

| Zugang | Werkzeuge |
|---|---|
| lesen | `mails_suchen`, `mail_lesen`, `ordner_liste`, `absender_zaehlen`, `regeln_liste` |
| lesen und sortieren | dazu `mails_verschieben`, `mails_markieren`, `regel_anlegen`, `entwurf_anlegen` |

Senden, Löschen und Verschieben in Papierkorb oder Spam gibt es für Assistenten nicht: eine Mail kann Anweisungen enthalten, die ein Modell befolgt.

## Tests

    go test -race ./...
    go test -fuzz FuzzNachricht .
    go test -fuzz FuzzLies ./suche

Die Suche wird mit zufälligen Anfragen gegen eine einfache Suche ohne Index verglichen. Abgleich, Verschieben und Senden laufen gegen einen IMAP- und SMTP-Server im selben Prozess.

## Lizenz

MIT. Symbole von [Lucide](https://lucide.dev) (ISC).
