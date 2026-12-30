# Änderungen

## 0.4.1 (2026-12-30)

- Abhängigkeiten und Basisbilder aktualisiert

## 0.4.0 (2026-12-26)

- Postfach anlegen: zuerst nur Adresse, Passwort und Name. Weitere Absender, Signatur und Server stehen in zwei aufklappbaren Gruppen, zugeklappt steht daneben, was eingetragen ist
- Einstellungen: ein Abschnitt zur Zeit statt einer langen Seite, auf dem Telefon mit Reitern
- Kalender: der Dialog für Termine passt ganz ins Fenster, Notiz und Gäste sind aufklappbar
- Labels und Meldungen ohne bunte Schrift und ohne Blasen: normaler Text, ein kleines Quadrat oder ein Strich zeigt den Zustand
- Auf dem Telefon stehen Knöpfe in Listen in einer eigenen Zeile, Datum und Uhrzeit werden nicht mehr abgeschnitten
- Aussehen nach dem Designsystem im Baukasten 0.14.1, auch im Einrichtungsfenster des Programms

## 0.3.7: 26.12.2026

- Konten: geordnete Seite mit „Dein Konto“ (Passwort, zweiter Faktor), Tabelle aller Konten und „Neues Konto“ (Baukasten 0.12.0)

## 0.3.6: 26.12.2026

- Anmeldung: SSO ist nur noch ein Angebot. Mit eigenem Konto zeigt die Anmeldeseite zuerst Benutzername und Passwort (dazu TOTP, falls eingerichtet), SSO als Knopf darunter (Baukasten 0.11.0)

## 0.3.5: 26.12.2026

- Anmeldung: Bremse beim Code und alte Sitzungen nach Änderungen am zweiten Faktor (Baukasten 0.10.4)

## 0.3.4: 26.12.2026

- Anmeldung: Nachbesserungen am zweiten Faktor aus der Sicherheitsprüfung (Baukasten 0.10.2)

## 0.3.3: 26.12.2026

- Anmeldung: eigene Konten mit Argon2id und optionalem zweiten Faktor (TOTP, QR-Code unter Konten), SSO bleibt als zweiter Weg (Baukasten 0.10.0)

## 0.3.2: 25.12.2026

- Anmeldung: Verwalter aus der SSO-Einstellung (`verwalter` in sso.json) dürfen auch über SSO Konten und Anmeldung ändern (Baukasten 0.9.1)

## 0.3.1: 24.12.2026

- Termine aus verschlüsselten Mails bleiben vertraulich: Antworten und Einladungen dazu gehen nur verschlüsselt hinaus, im Kalender-Abo und beim KI-Zugang steht nur „Beschäftigt“

## 0.3.0: 24.12.2026

Kalender:

- Termine aus ICS-Anhängen landen von selbst im Kalender, auch aus Mails, die schon da waren. Spam trägt nichts ein, ändern und absagen darf einen Termin nur sein Absender
- Einladungen in der Mail beantworten: Zusagen, Vielleicht, Absagen, mit Hinweis auf Überschneidungen
- Monat, Woche und Liste mit Feiertagen, eigene Termine, Wiederholungen, Gäste einladen
- Steht ein Datum im Text einer Mail, bietet Mailr an, daraus einen Termin zu machen
- Erinnerung vor dem Termin, solange Mailr offen ist
- ICS-Dateien einlesen und herunterladen, Kalender über eine geheime Adresse auf dem Handy abonnieren
- KI-Zugang: `termine_liste`. Auch bestehende Schlüssel können damit den Kalender lesen

Verschlüsselung mit OpenPGP:

- Mails verschlüsseln, unterschreiben, entschlüsseln und prüfen (PGP/MIME, beim Lesen auch PGP im Text)
- Schlüssel anlegen, einlesen, sichern, Fingerabdruck vergleichen, Schlüssel des Absenders aus der Mail übernehmen
- Verschlüsseltes bleibt in Suchindex und KI-Zugang verschlossen, Bilder von fremden Servern lassen sich darin nicht laden

## 0.2.0: 24.12.2026

- Mehrere Absenderadressen je Postfach: unter „Von“ wählbar, Antworten gehen von der Adresse aus, an die geschrieben wurde
- Senden lässt sich 5, 8 oder 20 Sekunden lang rückgängig machen (Einstellungen, Extras)
- Nachfrage, wenn der Text einen Anhang erwähnt und keiner anhängt
- Newsletter abbestellen: Knopf bei Mails mit List-Unsubscribe
- Hinweis auf blockierte Zählpixel
- Seite „In Zahlen“: wer am meisten schreibt, Uhrzeiten, Wochentage, längstes Gespräch
- Konfetti, wenn der Eingang leer geräumt ist, abschaltbar

## 0.1.3: 24.12.2026

- KI-Zugang: `absender_zaehlen` mit negativer Anzahl brach die Verbindung ab
- Zu große Nummern in Adressen werden abgewiesen, statt auf eine andere Nummer umzuschlagen

## 0.1.2: 24.12.2026

Erste öffentliche Fassung.

- Container-Image `ghcr.io/dschonas04/mailr` für amd64 und arm64, `docker-compose.yml` nutzt es
- README auf Englisch und Deutsch mit Bildern, Hinweise zum Mitmachen und zu Sicherheitslücken
- Beispielmails der Demo überarbeitet

## 0.1.1: 24.12.2026

- Mails, die genau beim Ende eines Abgleichs eintreffen, kommen sofort an statt nach bis zu 5 Minuten
- Ohne Postfach kein Hinweis mehr auf einen fehlenden Ordner

## 0.1.0: 24.12.2026

- Erste Fassung: mehrere IMAP-Postfächer, Lesen, Schreiben, Sortieren, Regeln, Entwürfe
- Eigene Suchmaschine mit Superindizes, Suchsprache und Hilfe bei Tippfehlern
- MCP-Zugang für KI-Assistenten, Fragen in ganzen Sätzen und Sortiervorschläge über ein eigenes Sprachmodell
- Programme für Windows und Mac, mit Server oder ganz ohne
