# Änderungen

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
