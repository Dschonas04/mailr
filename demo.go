package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// Postamt ist ein IMAP- und SMTP-Server im Speicher, für Demo und Tests. Was
// per SMTP hereinkommt, landet im Eingang.
type Postamt struct {
	Nutzer     *imapmemserver.User
	IMAP, SMTP int // Ports auf 127.0.0.1
	kennwort   string
	imap       *imapserver.Server
	smtp       *smtp.Server
}

const demoAdresse, demoKennwort, demoAlias = "ada@example.org", "demo", "Ada vom Verein <verein@example.org>"

func neuesPostamt() (*Postamt, error) {
	p := &Postamt{Nutzer: imapmemserver.NewUser(demoAdresse, demoKennwort), kennwort: demoKennwort}
	mem := imapmemserver.New()
	mem.AddUser(p.Nutzer)
	still := log.New(io.Discard, "", 0)
	p.imap = imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}},
		InsecureAuth: true, Logger: still,
	})
	for name, rolle := range map[string]imap.MailboxAttr{"INBOX": "", "Gesendet": imap.MailboxAttrSent, "Papierkorb": imap.MailboxAttrTrash,
		"Spam": imap.MailboxAttrJunk, "Archiv": imap.MailboxAttrArchive, "Einkauf": "", "Einkauf/Rechnungen": "", "Hochschule": "", "Reisen": ""} {
		o := &imap.CreateOptions{}
		if rolle != "" {
			o.SpecialUse = []imap.MailboxAttr{rolle}
		}
		if err := p.Nutzer.Create(name, o); err != nil {
			return nil, err
		}
	}
	il, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	sl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		il.Close()
		return nil, err
	}
	p.IMAP, p.SMTP = il.Addr().(*net.TCPAddr).Port, sl.Addr().(*net.TCPAddr).Port
	p.smtp = smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) { return &annahme{p: p}, nil }))
	p.smtp.AllowInsecureAuth, p.smtp.Domain, p.smtp.ErrorLog = true, "localhost", still
	go func() { _ = p.imap.Serve(il) }()
	go func() { _ = p.smtp.Serve(sl) }()
	return p, nil
}

func (p *Postamt) Zu() {
	p.imap.Close()
	p.smtp.Close()
}

// Lege legt eine Mail in einen Ordner.
func (p *Postamt) Lege(ordner, roh string, zeit time.Time, flags ...imap.Flag) error {
	_, err := p.Nutzer.Append(ordner, bytes.NewReader([]byte(roh)), &imap.AppendOptions{Time: zeit, Flags: flags})
	return err
}

func (p *Postamt) Konto(besitzer string) Konto {
	return Konto{Besitzer: besitzer, Name: "Ada Beispiel", Adresse: demoAdresse, Absender: "Ada Beispiel", Nutzer: demoAdresse, Kennwort: p.kennwort,
		IMAPHost: "127.0.0.1", IMAPPort: p.IMAP, IMAPTLS: "ohne", SMTPHost: "127.0.0.1", SMTPPort: p.SMTP, SMTPTLS: "ohne", Signatur: "Viele Grüße\nAda", Weitere: demoAlias}
}

type annahme struct {
	p  *Postamt
	da bool
}

func (a *annahme) AuthMechanisms() []string { return []string{sasl.Plain} }
func (a *annahme) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, nutzer, kennwort string) error {
		if nutzer != demoAdresse || kennwort != a.p.kennwort {
			return errors.New("falsches Passwort")
		}
		a.da = true
		return nil
	}), nil
}
func (a *annahme) Mail(string, *smtp.MailOptions) error {
	if !a.da {
		return smtp.ErrAuthRequired
	}
	return nil
}
func (a *annahme) Rcpt(string, *smtp.RcptOptions) error { return nil }
func (a *annahme) Data(r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return a.p.Lege("INBOX", string(b), time.Now())
}
func (a *annahme) Reset()        {}
func (a *annahme) Logout() error { return nil }

// ---------- Beispielmails ----------

type beispiel struct {
	ordner, von, betreff, text, html, anhang string
	an, abmelden                             string // leer: die Demo-Adresse, kein Verteiler
	termin                                   string // Einladung als ICS
	vor                                      time.Duration
	nr, auf                                  int
	flags                                    []imap.Flag
}

func (b beispiel) roh() string {
	var s strings.Builder
	kopf := func(k, v string) { s.WriteString(k + ": " + v + "\r\n") }
	name, adr, _ := strings.Cut(b.von, "<")
	an := "Ada Beispiel <" + demoAdresse + ">"
	if b.an != "" {
		an = b.an
	}
	if b.ordner == "Gesendet" {
		an, name, adr = b.von, "Ada Beispiel ", demoAdresse+">"
	}
	kopf("From", mime.QEncoding.Encode("utf-8", strings.TrimSpace(name))+" <"+adr)
	kopf("To", an)
	kopf("Subject", mime.QEncoding.Encode("utf-8", b.betreff))
	kopf("Date", time.Now().Add(-b.vor).Format(time.RFC1123Z))
	kopf("Message-ID", fmt.Sprintf("<demo-%d@example.org>", b.nr))
	if b.auf != 0 {
		kopf("References", fmt.Sprintf("<demo-%d@example.org>", b.auf))
	}
	if b.abmelden != "" {
		kopf("List-Unsubscribe", b.abmelden)
	}
	kopf("MIME-Version", "1.0")
	teil := func(typ, inhalt string) {
		kopf("Content-Type", typ+"; charset=utf-8")
		kopf("Content-Transfer-Encoding", "base64")
		s.WriteString("\r\n" + base64.StdEncoding.EncodeToString([]byte(inhalt)) + "\r\n")
	}
	if b.html == "" && b.anhang == "" && b.termin == "" {
		teil("text/plain", b.text)
		return s.String()
	}
	art := "alternative"
	if b.anhang != "" {
		art = "mixed"
	}
	s.WriteString("Content-Type: multipart/" + art + "; boundary=grenze\r\n\r\n--grenze\r\n")
	teil("text/plain", b.text)
	if b.html != "" {
		s.WriteString("--grenze\r\n")
		teil("text/html", b.html)
	}
	if b.termin != "" {
		s.WriteString("--grenze\r\n")
		teil("text/calendar; method=REQUEST", b.termin)
	}
	if b.anhang != "" {
		s.WriteString("--grenze\r\nContent-Disposition: attachment; filename=\"" + b.anhang + "\"\r\nContent-Type: application/pdf\r\n\r\n%PDF-1.4 Beispiel\r\n")
	}
	s.WriteString("--grenze--\r\n")
	return s.String()
}

// demoTermin beginnt in tage Tagen zur vollen Stunde.
func demoTermin(uid, titel, ort string, tage, stunde, dauer int, regel string) string {
	j := time.Now()
	b := time.Date(j.Year(), j.Month(), j.Day()+tage, stunde, 0, 0, 0, time.Local)
	return schreibICS("REQUEST", []Termin{{UID: uid + "@example.com", Titel: titel, Ort: ort, Beginn: b.Unix(), Ende: b.Add(time.Duration(dauer) * time.Hour).Unix(), Regel: regel, Zone: "Europe/Berlin",
		Organisator: Teilnehmer{Name: "Tobias Lang", Adresse: "tobias@example.com"}, Gaeste: []Teilnehmer{{Name: "Ada Beispiel", Adresse: demoAdresse}, {Name: "Mira Sommer", Adresse: "mira@example.com", Stand: "ja"}}}})
}

func beispiele() []beispiel {
	const std, tag = time.Hour, 24 * time.Hour
	gelesen, stern := []imap.Flag{imap.FlagSeen}, []imap.Flag{imap.FlagSeen, imap.FlagFlagged}
	return []beispiel{
		{ordner: "INBOX", nr: 1, vor: 25 * time.Minute, von: "Mira Sommer <mira@example.com>", betreff: "Wanderung am Sonntag",
			text: "Hallo Ada,\n\nder Wetterbericht sieht gut aus. Treffen wir uns um 9 Uhr am Bahnhof? Ich bringe Kaffee mit.\n\nBis Sonntag\nMira"},
		{ordner: "Gesendet", nr: 2, auf: 1, vor: 10 * time.Minute, von: "Mira Sommer <mira@example.com>", betreff: "Re: Wanderung am Sonntag", flags: gelesen,
			text: "Hallo Mira,\n\n9 Uhr passt. Ich kümmere mich um die Brote.\n\nAda"},
		{ordner: "INBOX", nr: 3, auf: 1, vor: 5 * time.Minute, von: "Mira Sommer <mira@example.com>", betreff: "Re: Wanderung am Sonntag",
			text: "Sehr gut. Die Strecke ist 14 km lang, feste Schuhe nicht vergessen."},
		{ordner: "INBOX", nr: 14, vor: 50 * time.Minute, von: "Tobias Lang <tobias@example.com>", betreff: "Einladung: Planung Vereinsfest", termin: demoTermin("fest", "Planung Vereinsfest", "Vereinsheim, Lindenweg 4", 5, 18, 2, ""),
			text: "Hallo Ada,\n\nwir verteilen die Aufgaben fürs Fest. Hast du Zeit?\n\nTobias"},
		{ordner: "INBOX", nr: 15, vor: 7 * tag, von: "Chor am Markt <chor@example.com>", betreff: "Proben im neuen Jahr", flags: gelesen, termin: demoTermin("chor", "Chorprobe", "Gemeindesaal", -7, 19, 2, "FREQ=WEEKLY"),
			text: "Liebe alle,\n\ndie Proben finden wieder jede Woche statt, der Termin hängt an."},
		{ordner: "INBOX", nr: 4, vor: 3 * std, von: "Technikladen <bestellung@shop.example>", betreff: "Bestellung 4711 erhalten: Monitor 27 Zoll", anhang: "Rechnung-4711.pdf",
			text: "Vielen Dank für Ihre Bestellung.\n\n1x Gaming-Monitor 27 Zoll, höhenverstellbar\t219,00 €\nVersand\t4,90 €\n\nDie Rechnung liegt als PDF bei.",
			html: `<div style="font-family:sans-serif"><h2>Vielen Dank für Ihre Bestellung</h2><table border="1" cellpadding="8" style="border-collapse:collapse"><tr><th>Artikel</th><th>Preis</th></tr><tr><td>1x Gaming-Monitor 27 Zoll, höhenverstellbar</td><td>219,00 €</td></tr><tr><td>Versand</td><td>4,90 €</td></tr></table><p>Die Rechnung liegt als PDF bei.</p><img src="https://shop.example/logo.png" alt="Technikladen"><script>alert(1)</script></div>`},
		{ordner: "INBOX", nr: 5, vor: 20 * std, von: "Prof. Jörg Müller <mueller@hochschule.example>", betreff: "Prüfungstermin Lernende Systeme", flags: stern,
			text: "Liebe Studierende,\n\ndie mündliche Prüfung findet am 9. Februar in Raum 2.14 statt. Bitte bringen Sie Ihr Projekt auf einem eigenen Rechner mit.\n\nJ. Müller"},
		{ordner: "INBOX", nr: 6, vor: 26 * std, von: "Bahnreise <buchung@bahn.example>", betreff: "Buchungsbestätigung Erfurt nach Hamburg", flags: gelesen,
			text: "Ihre Reise am 12. Januar\nErfurt Hbf ab 08:31, Hamburg Hbf an 12:24\nWagen 7, Platz 61\nAuftragsnummer 8812345"},
		{ordner: "INBOX", nr: 7, vor: 2 * tag, von: "Stadtwerke <kundenservice@stadtwerke.example>", betreff: "Ihre Stromrechnung Dezember", anhang: "Stromrechnung.pdf",
			text: "Guten Tag,\n\nder Abschlag von 64,00 € wird am 2. Januar abgebucht. Ihre Rechnungsnummer lautet 2026-55812."},
		{ordner: "INBOX", nr: 8, vor: 3 * tag, von: "Bibliothek <ausleihe@bib.example>", betreff: "Leihfrist endet in 3 Tagen", flags: gelesen,
			text: "Bitte geben Sie folgendes Buch zurück oder verlängern Sie es:\nMustererkennung und maschinelles Lernen"},
		{ordner: "INBOX", nr: 9, vor: 5 * tag, von: "Kochkiste Newsletter <news@kochkiste.example>", betreff: "Fünf Suppen für kalte Tage", abmelden: "<mailto:ab@kochkiste.example?subject=Abmelden>, <https://kochkiste.example/ab?wer=1>",
			html: `<p>Kürbis, Linse, Kartoffel, Tomate und Zwiebel: diese Woche dreht sich alles um den Suppentopf.</p><img src="https://zaehler.example/1.gif" width="1" height="1" alt="">`,
			text: "Kürbis, Linse, Kartoffel, Tomate und Zwiebel: diese Woche dreht sich alles um den Suppentopf."},
		{ordner: "INBOX", nr: 13, vor: 6 * tag, von: "Tobias Lang <tobias@example.com>", an: "verein@example.org", betreff: "Kuchen fürs Vereinsfest", flags: gelesen,
			text: "Hallo Ada,\n\nbringst du wieder den Apfelkuchen mit?\n\nTobias"},
		{ordner: "Hochschule", nr: 10, vor: 9 * tag, von: "Prüfungsamt <pruefungsamt@hochschule.example>", betreff: "Anmeldung zur Prüfung bestätigt", flags: gelesen,
			text: "Ihre Anmeldung zu Lernende Systeme ist eingegangen."},
		{ordner: "Einkauf/Rechnungen", nr: 11, vor: 40 * tag, von: "Festplattenhaus <info@platten.example>", betreff: "Rechnung zu Ihrer Bestellung 9921", flags: gelesen, anhang: "Rechnung-9921.pdf",
			text: "4 TB NAS-Festplatte, 119,00 €. Zahlbar innerhalb von 14 Tagen."},
		{ordner: "Spam", nr: 12, vor: 30 * std, von: "Glücksrad <gewinn@spam.example>", betreff: "Sie haben gewonnen!!!", text: "Klicken Sie jetzt auf den Link."},
	}
}

func starteDemo(ctx context.Context, besitzer string) (Konto, error) {
	p, err := neuesPostamt()
	if err != nil {
		return Konto{}, err
	}
	context.AfterFunc(ctx, p.Zu)
	for _, b := range beispiele() {
		if err := p.Lege(b.ordner, b.roh(), time.Now().Add(-b.vor), b.flags...); err != nil {
			return Konto{}, err
		}
	}
	return p.Konto(besitzer), nil
}
