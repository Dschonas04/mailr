package main

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/teambition/rrule-go"
)

func icsMail(von, betreff, methode, ics string) string {
	return "From: " + von + "\r\nTo: ada@example.org\r\nSubject: " + betreff + "\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nMessage-ID: <" + hashe(betreff + ics)[:12] + "@example.com>\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=g\r\n\r\n--g\r\nContent-Type: text/plain\r\n\r\nEinladung\r\n--g\r\nContent-Type: text/calendar; charset=utf-8; method=" + methode +
		"\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte(ics)) + "\r\n--g--\r\n"
}

func einladung(methode, uid string, folge int, mehr string) string {
	return "BEGIN:VCALENDAR\r\nMETHOD:" + methode + "\r\nBEGIN:VEVENT\r\nUID:" + uid + "\r\nSEQUENCE:" + string(rune('0'+folge)) + "\r\nDTSTAMP:20261224T100000Z\r\nORGANIZER;CN=Mira:mailto:mira@example.com\r\n" +
		"ATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:verein@example.org\r\n" + mehr + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
}

func TestICSLesen(t *testing.T) {
	k, err := liesICS("BEGIN:VCALENDAR\nMETHOD:request\nBEGIN:VTIMEZONE\nTZID:Eigene\nBEGIN:STANDARD\nDTSTART:16010101T030000\nTZOFFSETTO:+0100\nRRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10\nEND:STANDARD\n" +
		"BEGIN:DAYLIGHT\nDTSTART:16010101T020000\nTZOFFSETTO:+0200\nRRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=3\nEND:DAYLIGHT\nEND:VTIMEZONE\n" +
		"BEGIN:VEVENT\nUID:1\nSUMMARY:Besprechung\\, mit Kom\n ma\\nund mehr\nDTSTART;TZID=\"W. Europe Standard Time\":20270115T090000\nDURATION:PT1H30M\nBEGIN:VALARM\nDESCRIPTION:falsch\nEND:VALARM\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:2\nSUMMARY:Sommer\nDTSTART;TZID=Eigene:20270715T090000\nDTEND;TZID=Eigene:20270715T100000\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:3\nSUMMARY:Urlaub\nDTSTART;VALUE=DATE:20270801\nDTEND;VALUE=DATE:20270815\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nUID:4\nDTSTART:Unsinn\nEND:VEVENT\nBEGIN:VEVENT\nUID:5\nDTSTART;TZID=/x.org/Europe/Berlin:20270715T090000\nRRULE:FREQ=SECONDLY\nEND:VEVENT\nEND:VCALENDAR")
	if err != nil || k.Methode != "REQUEST" || len(k.Termine) != 4 {
		t.Fatalf("%v %+v", err, k)
	}
	utc := func(u int64) string { return time.Unix(u, 0).UTC().Format("02.01.2006 15:04") }
	a, b, c, d := k.Termine[0], k.Termine[1], k.Termine[2], k.Termine[3]
	if a.Titel != "Besprechung, mit Komma und mehr" || a.Notiz != "" || utc(a.Beginn) != "15.01.2027 08:00" || a.Ende-a.Beginn != 5400 || a.Zone != "Europe/Berlin" {
		t.Errorf("Windows-Zone: %+v", a)
	}
	if utc(b.Beginn) != "15.07.2027 07:00" {
		t.Errorf("eigene Zone im Sommer: %s", utc(b.Beginn))
	}
	if !c.Ganztags || c.Ende-c.Beginn != 14*86400 {
		t.Errorf("ganztägig: %+v", c)
	}
	if d.Regel != "" || utc(d.Beginn) != "15.07.2027 07:00" {
		t.Errorf("Regel im Sekundentakt: %+v", d)
	}
	if _, err := liesICS("Hallo"); err == nil {
		t.Error("Text ist kein Kalender")
	}
}

func TestICSHinUndZurueck(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	b := time.Date(2027, 3, 22, 18, 30, 0, 0, berlin)
	alt := Termin{UID: "x@y", Folge: 3, Titel: strings.Repeat("Prüfung, größer; ", 12) + `\n`, Ort: "Raum 2.14", Notiz: "Zeile 1\nZeile 2", Beginn: b.Unix(), Ende: b.Unix() + 3600,
		Zone: "Europe/Berlin", Regel: "FREQ=WEEKLY;COUNT=4", Ausser: []int64{b.AddDate(0, 0, 14).Unix()}, Organisator: Teilnehmer{Name: `Ada "die Erste"`, Adresse: "ada@example.org"},
		Gaeste: []Teilnehmer{{Name: "Mira; Sommer", Adresse: "mira@example.com", Stand: "ja"}}}
	alt.Titel = strings.TrimSpace(alt.Titel)
	s := schreibICS("REQUEST", []Termin{alt})
	for z := range strings.SplitSeq(s, "\r\n") {
		if len(z) > 75 {
			t.Errorf("Zeile zu lang: %q", z)
		}
	}
	k, err := liesICS(s)
	if err != nil || len(k.Termine) != 1 {
		t.Fatal(err, s)
	}
	n := k.Termine[0]
	if n.Titel != alt.Titel || n.Notiz != alt.Notiz || n.Beginn != alt.Beginn || n.Ende != alt.Ende || n.Zone != alt.Zone || n.Regel != alt.Regel || len(n.Ausser) != 1 || n.Ausser[0] != alt.Ausser[0] ||
		n.Gaeste[0] != alt.Gaeste[0] || n.Organisator.Name != "Ada 'die Erste'" {
		t.Errorf("\n%+v\n%+v\n%s", alt, n, s)
	}
	// Nur die mitgeschickte Zeitzone, ohne den Namen zu kennen
	k, _ = liesICS(strings.ReplaceAll(s, "Europe/Berlin", "Irgendwo"))
	if k.Termine[0].Beginn != alt.Beginn {
		t.Error("mitgeschickte Zeitzone falsch gelesen")
	}
}

func TestVorkommen(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	b := time.Date(2027, 3, 22, 9, 0, 0, 0, berlin)
	l := vorkommen("FREQ=WEEKLY", b, b, b.AddDate(0, 0, 15))
	if len(l) != 3 || l[1].Hour() != 9 || l[1].Sub(l[0]) != 167*time.Hour {
		t.Errorf("Sommerzeit: %v", l)
	}
	if l := vorkommen("FREQ=DAILY;COUNT=3", b, b, b.AddDate(1, 0, 0)); len(l) != 3 {
		t.Errorf("COUNT: %v", l)
	}
	anfang := time.Now()
	for _, r := range []string{"FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30", "FREQ=DAILY;INTERVAL=0", "FREQ=YEARLY;BYHOUR=1,2,3;BYMINUTE=1,2,3", "FREQ=DAILY;UNTIL=19000101T000000Z", "FREQ=WEEKLY;BYSETPOS=400", "Quatsch", "FREQ=DAILY;INTERVAL=-1"} {
		vorkommen(r, fruehester, b, b.AddDate(1, 0, 0))
	}
	if d := time.Since(anfang); d > 3*time.Second {
		t.Errorf("böse Regeln brauchen %s", d)
	}
}

// Aus fremden Mails kommen auch Regeln, die nur Rechenzeit kosten sollen.
func TestTeureKalender(t *testing.T) {
	b := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, r := range []string{"FREQ=DAILY", "FREQ=DAILY;COUNT=4000;BYMONTH=2;BYMONTHDAY=30", "FREQ=WEEKLY;INTERVAL=3;BYDAY=MO,TU,WE,TH,FR", "FREQ=YEARLY;BYDAY=MO,TU,WE,TH,FR,SA,SU", "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29;BYDAY=MO"} {
		anfang := time.Now()
		for range 20 {
			vorkommen(r, fruehester, b, b.AddDate(0, 0, 42))
		}
		if d := time.Since(anfang) / 20; d > 200*time.Millisecond {
			t.Errorf("%s: %s", r, d)
		} else {
			t.Logf("%s: %s", r, d)
		}
	}
	leer := strings.Repeat("BEGIN:VEVENT\nUID:1\nDTSTART:19000101T100000Z\nRRULE:FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30\nEND:VEVENT\n", 200)
	jetzt := time.Now()
	if k, err := liesICS("BEGIN:VCALENDAR\n" + leer + "END:VCALENDAR"); err != nil || len(k.Termine) != 200 || k.Termine[0].Regel != "" || time.Since(jetzt) > 5*time.Second {
		t.Errorf("30. Februar: %v %s", err, time.Since(jetzt))
	}
	// Der Sprung nach vorn darf nichts verschieben
	start := time.Date(2020, 1, 1, 9, 0, 0, 0, time.UTC)
	for _, r := range []string{"FREQ=DAILY;INTERVAL=5", "FREQ=WEEKLY;INTERVAL=3;BYDAY=MO,WE,SU", "FREQ=WEEKLY;INTERVAL=2;WKST=SU;BYDAY=SA,SU", "FREQ=DAILY;BYDAY=TU;BYMONTH=1,6", "FREQ=MONTHLY;INTERVAL=5;BYDAY=-1FR", "FREQ=MONTHLY;INTERVAL=2;BYMONTHDAY=31"} {
		o, _ := liesRegel(r, time.UTC)
		o.Dtstart = start
		x, _ := rrule.NewRRule(*o)
		ist, soll := vorkommen(r, start, b, b.AddDate(0, 6, 0)), x.Between(b, b.AddDate(0, 6, 0), true)
		if len(soll) == 0 || !slices.Equal(ist, soll) {
			t.Errorf("%s: %v statt %v", r, ist, soll)
		}
	}
	var s strings.Builder
	s.WriteString("BEGIN:VCALENDAR\nBEGIN:VTIMEZONE\nTZID:X\n")
	for range 100 {
		s.WriteString("BEGIN:STANDARD\nDTSTART:00010101T000000\nTZOFFSETTO:+0100\nRRULE:FREQ=YEARLY;BYDAY=MO,TU,WE,TH,FR,SA,SU\nEND:STANDARD\n")
	}
	s.WriteString("END:VTIMEZONE\n")
	for i := range 50 {
		s.WriteString("BEGIN:VEVENT\nUID:" + zahl64(int64(i)) + "\nDTSTART;TZID=X:20270101T100000\nEXDATE;TZID=X:" + strings.Repeat("20270102T100000,", 2000) + "20270103T100000\nEND:VEVENT\n")
	}
	s.WriteString("END:VCALENDAR")
	anfang := time.Now()
	k, err := liesICS(s.String())
	if d := time.Since(anfang); err != nil || len(k.Termine) != 50 || d > 10*time.Second {
		t.Errorf("%v, %d Termine, %s", err, len(k.Termine), d)
	} else {
		t.Logf("Zeitzonen: %s", d)
	}
}

func TestAusnahmenVonFremden(t *testing.T) {
	p := stelleAuf(t)
	const mira, eva = "Mira <mira@example.com>", "Eva <eva@example.net>"
	reihe := "SUMMARY:Reihe\r\nDTSTART:20270201T100000Z\r\nRRULE:FREQ=DAILY;COUNT=3"
	ausnahme := "SUMMARY:Umgeleitet\r\nRECURRENCE-ID:20270202T100000Z\r\nDTSTART:20270202T150000Z"
	titel := func() string {
		var s []string
		for _, x := range p.termine().Termine {
			s = append(s, x.Titel)
		}
		return strings.Join(s, " ")
	}
	p.kommt(icsMail(mira, "Reihe", "REQUEST", einladung("REQUEST", "r", 0, reihe)))
	p.kommt(icsMail(eva, "Danach", "REQUEST", einladung("REQUEST", "r", 5, ausnahme)))
	if s := titel(); s != "Reihe Reihe Reihe" {
		t.Errorf("fremde Ausnahme: %s", s)
	}
	p.kommt(icsMail(mira, "Verlegt", "REQUEST", einladung("REQUEST", "r", 1, ausnahme)))
	if s := titel(); s != "Reihe Umgeleitet Reihe" {
		t.Errorf("eigene Ausnahme: %s", s)
	}

	// Schickt jemand vorab eine Ausnahme, wird nichts gelöscht und nichts
	// vermischt. Von Hand geht es.
	p.kommt(icsMail(eva, "Vorab", "REQUEST", einladung("REQUEST", "v", 0, strings.ReplaceAll(ausnahme, "Umgeleitet", "Vorab"))))
	p.kommt(icsMail(mira, "Zweite", "REQUEST", einladung("REQUEST", "v", 0, strings.ReplaceAll(reihe, "Reihe", "Zweite"))))
	if s := titel(); strings.Count(s, "Vorab") != 1 || strings.Contains(s, "Zweite") {
		t.Errorf("vorab: %s", s)
	}
	p.ruf("POST", "/api/mail/"+itoa(p.eine("betreff:zweite").ID)+"/termine", obj{}, nil)
	if s := titel(); strings.Count(s, "Zweite") != 3 || strings.Contains(s, "Vorab") {
		t.Errorf("von Hand: %s", s)
	}

	// Ein Absender kann den Kalender nicht fluten, auch nicht auf dem Umweg über
	// erst einfache Termine. Andere kommen weiter durch.
	flut := func(folge, regel string) string {
		var s strings.Builder
		s.WriteString("BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\n")
		for i := range 60 {
			s.WriteString("BEGIN:VEVENT\r\nUID:flut" + zahl64(int64(i)) + "\r\nSEQUENCE:" + folge + "\r\nDTSTAMP:20261224T100000Z\r\nORGANIZER:mailto:eva@example.net\r\nSUMMARY:Flut\r\nDTSTART:20270801T100000Z\r\n" + regel + "END:VEVENT\r\n")
		}
		return s.String() + "END:VCALENDAR\r\n"
	}
	reihen := func() (n int) {
		l, _ := p.a.sp.termineRoh(ich, "weg=0")
		for _, x := range l {
			if x.Regel != "" && x.Von == "eva@example.net" {
				n++
			}
		}
		return
	}
	p.kommt(icsMail(eva, "Flut eins", "REQUEST", flut("0", "")))
	p.kommt(icsMail(eva, "Flut zwei", "REQUEST", flut("1", "RRULE:FREQ=DAILY\r\n")))
	if n := reihen(); n != maxReihenJe {
		t.Errorf("%d Reihen von einem Absender", n)
	}
	// Löschen und eine neue Fassung schicken hilft auch nicht
	if _, err := p.a.sp.db.Exec("UPDATE termine SET weg=1 WHERE inhalt->>'von'='eva@example.net'"); err != nil {
		t.Fatal(err)
	}
	p.kommt(icsMail(eva, "Flut drei", "REQUEST", flut("2", "RRULE:FREQ=DAILY\r\n")))
	if n := reihen(); n != maxReihenJe {
		t.Errorf("%d Reihen nach dem Löschen", n)
	}
	// Ist die Grenze voll, darf Mira ihre bestehende, beantwortete Reihe trotzdem verlegen
	if _, err := p.a.sp.db.Exec("UPDATE termine SET inhalt=json_set(inhalt,'$.von','mira@example.com') WHERE inhalt->>'von'='eva@example.net' AND inhalt->>'regel'<>''"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.a.sp.db.Exec("UPDATE termine SET inhalt=json_set(inhalt,'$.antwort','ja') WHERE uid='r'"); err != nil {
		t.Fatal(err)
	}
	p.kommt(icsMail(mira, "Neue Zeit", "REQUEST", einladung("REQUEST", "r", 7, strings.ReplaceAll(strings.ReplaceAll(reihe, "Reihe", "Verlegte"), "T10", "T12"))))
	if s := titel(); strings.Count(s, "Verlegte") != 3 {
		t.Errorf("Verlegung bei voller Grenze: %s", s)
	}
	// Ohne Absender trägt sich nichts ein
	vorher := titel()
	p.kommt(strings.Replace(icsMail(eva, "Namenlos", "REQUEST", einladung("REQUEST", "ohne", 0, reihe)), "From: "+eva+"\r\n", "", 1))
	if titel() != vorher {
		t.Error("Termin ohne Absender")
	}
	p.kommt(icsMail("Tom <tom@example.com>", "Toms Reihe", "REQUEST", einladung("REQUEST", "tom", 0, strings.ReplaceAll(reihe, "Reihe", "Tom"))))
	if s := titel(); strings.Count(s, "Tom") != 3 {
		t.Error("nach der Flut kommt niemand mehr durch")
	}

	// Selbst angelegte Reihen ändert keine Mail
	p.ruf("POST", "/api/termine", obj{"titel": "Meins", "beginn": "2027-05-01T10:00", "ende": "2027-05-01T11:00", "zone": "UTC", "regel": "FREQ=DAILY;COUNT=2"}, nil)
	var uid string
	for _, x := range p.termine().Termine {
		if x.Titel == "Meins" {
			uid = x.UID
		}
	}
	p.kommt(icsMail(mira, "Fremd", "REQUEST", einladung("REQUEST", uid, 3, strings.ReplaceAll(ausnahme, "202702", "202705"))))
	if s := titel(); strings.Count(s, "Umgeleitet") != 1 || strings.Count(s, "Meins") != 2 {
		t.Errorf("eigene Reihe geändert: %s", s)
	}
}

func FuzzICS(f *testing.F) {
	f.Add(einladung("REQUEST", "a", 0, "DTSTART:20270101T100000Z\nRRULE:FREQ=DAILY;COUNT=5\nEXDATE:20270102T100000Z"))
	f.Add("BEGIN:VCALENDAR\nBEGIN:VTIMEZONE\nTZID:X\nBEGIN:STANDARD\nTZOFFSETTO:+0100\nDTSTART:20000101T000000\nEND:STANDARD\nEND:VTIMEZONE\nBEGIN:VEVENT\nUID:1\nDTSTART;TZID=X:20270101T000000\nEND:VEVENT")
	f.Fuzz(func(t *testing.T, s string) {
		k, err := liesICS(s)
		if err != nil {
			return
		}
		for _, x := range k.Termine {
			if x.Ende < x.Beginn {
				t.Fatalf("Ende vor Beginn: %+v", x)
			}
			if x.Regel != "" {
				vorkommen(x.Regel, time.Unix(x.Beginn, 0).In(x.ort()), time.Unix(1.8e9, 0), time.Unix(1.803e9, 0))
			}
		}
		if len(k.Termine) > 0 {
			if n, err := liesICS(schreibICS("PUBLISH", k.Termine)); err != nil || len(n.Termine) > len(k.Termine) {
				t.Fatalf("%v: %d Termine wurden %d", err, len(k.Termine), len(n.Termine))
			}
		}
	})
}

func TestErkenneTermin(t *testing.T) {
	mail := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local) // Donnerstag
	for text, will := range map[string]string{
		"die mündliche Prüfung findet am 9. Februar in Raum 2.14 statt.":    "2027-02-09  Raum 2.14",
		"Treffen am 12.1.2027 um 14:30 Uhr?":                                "2027-01-12 14:30 ",
		"Kommst du am Sonntag um 9 Uhr zum Bahnhof?":                        "2026-12-27 09:00 ",
		"Morgen ab 18 Uhr Glühwein":                                         "2026-12-25 18:00 ",
		"Let's meet on January 5th at 15:00":                                "2027-01-05 15:00 ",
		"Termin: 2027-03-01, 8:15":                                          "2027-03-01 08:15 ",
		"Um 19 Uhr am 28. Dezember geht es los":                             "2026-12-28 19:00 ",
		"Guten Morgen Ada":                                                  "",
		"Sie haben heute gewonnen":                                          "",
		"Kostet 7.50 Euro, Version 1.2.3":                                   "",
		"Danke für den Abend am 20. Dezember":                               "",
		"am 31.2.2027":                                                      "",
		"> am 9. Februar":                                                   "",
		"Gern!\n\nAm 23.12.2026 schrieb Mira:\nWir sehen uns am 9. Februar": "",
	} {
		ist := ""
		if v := erkenneTermin(text, mail); v != nil {
			ist = v.Tag + " " + v.Zeit + " " + v.Ort
		}
		if ist != will {
			t.Errorf("%q: %q statt %q", text, ist, will)
		}
	}
	for j, tag := range map[int]string{2024: "2024-04-01", 2026: "2026-04-06", 2027: "2027-03-29", 2038: "2038-04-26"} {
		if f := feiertage(j); f[2].Tag != tag {
			t.Errorf("Ostermontag %d: %s", j, f[2].Tag)
		}
	}
}

type terminListe struct {
	Termine []struct {
		Termin
		MailNr uint32
	}
	Feiertage []Feiertag
}

func (p *pruefstand) termine() terminListe {
	p.t.Helper()
	var l terminListe
	if c := p.ruf("GET", "/api/termine?zone=Europe/Berlin&von=1798757999&bis=1830207600", nil, &l); c != 200 { // 2027
		p.t.Fatalf("Termine: %d", c)
	}
	return l
}

func (p *pruefstand) kommt(roh string) {
	p.t.Helper()
	vorher := len(p.finde(""))
	if err := p.post.Lege("INBOX", roh, time.Now()); err != nil {
		p.t.Fatal(err)
	}
	p.a.ab.Anstossen(p.k.ID)
	p.bis("Mail da", func() bool { return len(p.finde("")) > vorher })
}

func TestEinladungen(t *testing.T) {
	p := stelleAuf(t)
	const wann = "SUMMARY:Planung\r\nDTSTART:20270201T100000Z\r\nDTEND:20270201T110000Z"
	const mira = "Mira <mira@example.com>"
	p.kommt(icsMail(mira, "Eins", "REQUEST", einladung("REQUEST", "u1", 1, wann)))
	l := p.termine()
	if len(l.Termine) != 1 || !l.Termine[0].Einladung || l.Termine[0].MailNr == 0 || len(l.Feiertage) != 9 {
		t.Fatalf("%+v", l)
	}
	id := l.Termine[0].ID

	// Eine zweite Einladung zur selben Zeit nennt die Überschneidung
	p.kommt(icsMail(mira, "Zwei", "REQUEST", einladung("REQUEST", "u2", 0, "SUMMARY:Anderes\r\nDTSTART:20270201T103000Z")))
	var m struct{ Termine []MailTermin }
	p.ruf("GET", "/api/mail/"+itoa(p.eine("betreff:zwei").ID), nil, &m)
	if len(m.Termine) != 1 || !m.Termine[0].Da || strings.Join(m.Termine[0].Gleichzei, "") != "Planung" {
		t.Fatalf("%+v", m)
	}

	// Zusagen: geht an die Organisatorin, von der eingeladenen Adresse
	if c := p.ruf("POST", "/api/termine/"+itoa(id)+"/antwort", obj{"antwort": "ja"}, nil); c != 200 {
		t.Fatalf("Zusage: %d", c)
	}
	p.bis("Antwort verschickt", func() bool { return len(p.finde("betreff:zusage in:gesendet")) == 1 })
	roh, _ := p.a.sp.hole(p.finde("betreff:zusage in:gesendet")[0].hash)
	n := liesNachricht(roh)
	k, err := liesICS(n.Kalender[0])
	if err != nil || k.Methode != "REPLY" || len(k.Termine[0].Gaeste) != 1 || k.Termine[0].Gaeste[0].Adresse != "verein@example.org" || k.Termine[0].Gaeste[0].Stand != "ja" || adresse(n.Von) != "verein@example.org" || k.Termine[0].UID != "u1" {
		t.Fatalf("%v %+v %s", err, k, n.Von)
	}
	if !strings.Contains(string(roh), "multipart/alternative") || !strings.Contains(strings.ToLower(string(roh)), "method=reply") {
		t.Errorf("Aufbau der Antwort: %s", roh)
	}

	eins := func() Termin {
		for _, x := range p.termine().Termine {
			if x.UID == "u1" {
				return x.Termin
			}
		}
		return Termin{}
	}
	// Fremde dürfen weder ändern noch absagen, Älteres zählt nicht
	p.kommt(icsMail("Eva <eva@example.net>", "Falsch", "CANCEL", einladung("CANCEL", "u1", 9, wann)))
	p.kommt(icsMail(mira, "Alt", "REQUEST", einladung("REQUEST", "u1", 0, strings.Replace(wann, "Planung", "Alt", 1))))
	if x := eins(); x.Titel != "Planung" || x.Abgesagt || x.Antwort != "ja" {
		t.Fatalf("%+v", x)
	}
	// Eine Verlegung setzt die Zusage zurück, die Absage streicht den Termin
	p.kommt(icsMail(mira, "Neu", "REQUEST", einladung("REQUEST", "u1", 2, strings.ReplaceAll(wann, "20270201", "20270203"))))
	if x := eins(); x.Antwort != "" || time.Unix(x.Beginn, 0).UTC().Day() != 3 || x.ID != id {
		t.Fatalf("%+v", x)
	}
	p.kommt(icsMail(mira, "Ab", "CANCEL", einladung("CANCEL", "u1", 3, "SUMMARY:x")))
	if x := eins(); !x.Abgesagt || x.Titel != "Planung" {
		t.Fatalf("%+v", x)
	}
	if c := p.ruf("POST", "/api/termine/"+itoa(id)+"/antwort", obj{"antwort": "ja"}, nil); c != 400 {
		t.Errorf("Zusage zu Abgesagtem: %d", c)
	}

	// Gelöschtes kommt nicht mit einer Kopie zurück, nur von Hand
	zwei := p.finde("betreff:zwei")[0]
	p.ruf("DELETE", "/api/termine/"+itoa(p.id("u2")), nil, nil)
	p.kommt(icsMail(mira, "Zwei Kopie", "REQUEST", einladung("REQUEST", "u2", 0, "SUMMARY:Anderes\r\nDTSTART:20270201T103000Z")))
	if p.id("u2") != 0 {
		t.Error("gelöschter Termin ist wieder da")
	}
	p.ruf("POST", "/api/mail/"+itoa(zwei.ID)+"/termine", obj{}, nil)
	if p.id("u2") == 0 {
		t.Error("lässt sich nicht wieder eintragen")
	}

	// Spam trägt nichts ein
	if err := p.post.Lege("Spam", icsMail("x <x@spam.example>", "Spamtermin", "REQUEST", einladung("REQUEST", "u3", 0, wann)), time.Now()); err != nil {
		t.Fatal(err)
	}
	p.a.ab.Anstossen(p.k.ID)
	p.bis("Spam da", func() bool { return len(p.finde("in:spam betreff:spamtermin")) == 1 })
	if p.id("u3") != 0 {
		t.Error("Termin aus Spam im Kalender")
	}
}

func itoa(n uint32) string  { return strconv.FormatUint(uint64(n), 10) }
func zahl64(n int64) string { return strconv.FormatInt(n, 10) }

func (p *pruefstand) id(uid string) uint32 {
	for _, x := range p.termine().Termine {
		if x.UID == uid {
			return x.ID
		}
	}
	return 0
}

func TestEigeneTermine(t *testing.T) {
	p := stelleAuf(t)
	neu := obj{"titel": "Chorprobe", "beginn": "2027-03-22T18:00", "ende": "2027-03-22T19:30", "zone": "Europe/Berlin", "regel": "FREQ=WEEKLY;COUNT=3", "gaeste": "Mira <mira@example.com>, tom@example.com",
		"konto": p.k.ID, "von": "verein@example.org"}
	var a struct {
		ID      uint32
		Hinweis string
	}
	if c := p.ruf("POST", "/api/termine", neu, &a); c != 200 || a.Hinweis != "" {
		t.Fatalf("%d %+v", c, a)
	}
	l := p.termine().Termine
	if len(l) != 3 || time.Unix(l[2].Beginn, 0).UTC().Hour() != 16 || l[0].Organisator.Adresse != "verein@example.org" {
		t.Fatalf("%+v", l)
	}
	p.bis("Einladung verschickt", func() bool { return len(p.finde("betreff:einladung in:gesendet")) == 1 })

	// Mira sagt zu, Tom darf nicht für sie absagen
	antwort := func(von, stand string) string {
		return icsMail(von, stand+von, "REPLY", "BEGIN:VCALENDAR\nMETHOD:REPLY\nBEGIN:VEVENT\nUID:"+l[0].UID+"\nDTSTAMP:20261224T100000Z\nDTSTART:20270322T170000Z\nATTENDEE;PARTSTAT="+stand+":mailto:mira@example.com\nEND:VEVENT\nEND:VCALENDAR\n")
	}
	p.kommt(antwort("Mira <mira@example.com>", "ACCEPTED"))
	p.kommt(antwort("Tom <tom@example.com>", "DECLINED"))
	if g := p.termine().Termine[0].Gaeste; g[0].Stand != "ja" || g[1].Stand != "" {
		t.Fatalf("%+v", g)
	}

	// Einen Tag streichen, dann Tom ausladen, dann alles absagen
	p.ruf("DELETE", "/api/termine/"+itoa(a.ID)+"?nur="+zahl64(l[1].Beginn), nil, nil)
	if n := len(p.termine().Termine); n != 2 {
		t.Fatalf("%d Tage übrig", n)
	}
	neu["id"], neu["gaeste"] = a.ID, "mira@example.com"
	p.ruf("POST", "/api/termine", neu, &a)
	if x := p.termine().Termine; len(x) != 2 || x[0].Gaeste[0].Stand != "ja" || x[0].Folge != 2 {
		t.Fatalf("%+v", x)
	}
	p.ruf("DELETE", "/api/termine/"+itoa(a.ID), nil, nil)
	p.bis("abgesagt", func() bool { return len(p.finde("betreff:abgesagt in:gesendet")) == 2 })
	if n := len(p.termine().Termine); n != 0 {
		t.Fatalf("%d übrig", n)
	}
	for _, f := range []obj{{"titel": "", "beginn": "2027-01-01T10:00", "ende": "2027-01-01T11:00"}, {"titel": "x", "beginn": "2027-01-01T10:00", "ende": "2027-01-01T09:00"},
		{"titel": "x", "beginn": "gestern", "ende": ""}, {"titel": "x", "beginn": "2027-01-01T10:00", "ende": "2027-01-01T11:00", "regel": "FREQ=SECONDLY"},
		{"titel": "x", "beginn": "2027-01-01T10:00", "ende": "2027-01-01T11:00", "gaeste": "mira@example.com", "konto": 99}} {
		if c := p.ruf("POST", "/api/termine", f, nil); c != 400 {
			t.Errorf("%v: %d", f, c)
		}
	}
}

func TestKalenderAbo(t *testing.T) {
	p := stelleAuf(t)
	p.ruf("POST", "/api/termine", obj{"titel": "Urlaub", "beginn": "2027-08-01", "ende": "2027-08-14", "ganztags": true}, nil)
	if l := p.termine().Termine; len(l) != 1 || l[0].Ende-l[0].Beginn != 14*86400 {
		t.Fatalf("%+v", l)
	}
	var a struct{ Weg string }
	p.ruf("POST", "/api/kalenderabo", obj{}, &a)
	hole := func(weg string) (int, string) {
		r, err := http.Get(p.web.URL + weg)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	c, s := hole(a.Weg)
	if c != 200 || !strings.Contains(s, "SUMMARY:Urlaub") {
		t.Fatalf("%d %s", c, s)
	}
	if c, _ := hole("/abo/falsch.ics"); c != 404 {
		t.Errorf("falscher Schlüssel: %d", c)
	}
	alt := a.Weg
	p.ruf("POST", "/api/kalenderabo", obj{}, &a)
	if c, _ := hole(alt); c != 404 {
		t.Errorf("alter Schlüssel gilt weiter: %d", c)
	}
	p.ruf("DELETE", "/api/kalenderabo", nil, nil)
	if c, _ := hole(a.Weg); c != 404 {
		t.Errorf("Abo nach dem Abschalten: %d", c)
	}

	// Einlesen: eine Datei von anderswo, zweimal bleibt einmal
	for range 2 {
		var form bytes.Buffer
		m := multipart.NewWriter(&form)
		d, _ := m.CreateFormFile("datei", "k.ics")
		_, _ = d.Write([]byte("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:fern\nSUMMARY:Konzert\nDTSTART:20270601T180000Z\nEND:VEVENT\nEND:VCALENDAR"))
		m.Close()
		r, _ := http.NewRequest("POST", p.web.URL+"/api/termine/einlesen", &form)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("X-Mailr", "1")
		r.Header.Set("Origin", p.web.URL)
		x, err := http.DefaultClient.Do(r)
		if err != nil || x.StatusCode != 200 {
			t.Fatal(err, x)
		}
		x.Body.Close()
	}
	if n := len(p.termine().Termine); n != 2 {
		t.Fatalf("%d Termine nach dem Einlesen", n)
	}
	// Andere sehen nichts davon
	if l, _ := p.a.sp.termineVon("andere", time.Unix(0, 0), time.Unix(4e9, 0)); len(l) != 0 {
		t.Error("fremde Termine sichtbar")
	}
}
