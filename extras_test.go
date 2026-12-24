package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func (p *pruefstand) sendeBrief(b Brief) (int, string) {
	p.t.Helper()
	var s bytes.Buffer
	f := multipart.NewWriter(&s)
	j, _ := json.Marshal(b)
	_ = f.WriteField("brief", string(j))
	f.Close()
	r, _ := http.NewRequest("POST", p.web.URL+"/api/senden", &s)
	r.Header.Set("Content-Type", f.FormDataContentType())
	r.Header.Set("X-Mailr", "1")
	r.Header.Set("Origin", p.web.URL)
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		p.t.Fatal(err)
	}
	defer a.Body.Close()
	x, _ := io.ReadAll(a.Body)
	return a.StatusCode, string(x)
}

func TestWeitereAbsender(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	k := p.k
	k.Kennwort = ""
	k.Weitere = " Ada im Verein <verein@example.org>\r\nshop@example.org; ADA@example.org\n\n"
	// Die Testserver laufen auf freien Ports, die der Dienst sonst ablehnt.
	if err := k.pruefe(); err != nil {
		t.Fatal(err)
	}
	k.Kennwort = p.k.Kennwort
	if err := p.a.sp.speichereKonto(&k); err != nil {
		t.Fatal(err)
	}
	var o struct{ Konten []struct{ Absender []string } }
	p.ruf("GET", "/api/ordner", nil, &o)
	if got := strings.Join(o.Konten[0].Absender, " "); got != "ada@example.org verein@example.org shop@example.org" {
		t.Fatalf("Absender: %s", got)
	}

	for _, f := range []struct{ waehle, von string }{
		{"", `"Ada Beispiel" <ada@example.org>`},
		{"Verein@example.org", `"Ada im Verein" <verein@example.org>`},
		{"shop@example.org", `"Ada Beispiel" <shop@example.org>`},
	} {
		betreff := "Probe von " + f.waehle + " Ende"
		if c, x := p.sendeBrief(Brief{Konto: k.ID, Von: f.waehle, An: "mira@example.com", Betreff: betreff, Text: "x"}); c != 200 {
			t.Fatalf("%q: %d %s", f.waehle, c, x)
		}
		p.bis("angekommen", func() bool { return len(p.finde(`"`+betreff+`" in:eingang`)) == 1 })
		if m := p.eine(`"` + betreff + `" in:eingang`); m.Von != f.von {
			t.Errorf("%q: Absender %s, erwartet %s", f.waehle, m.Von, f.von)
		}
	}
	if c, x := p.sendeBrief(Brief{Konto: k.ID, Von: "chefin@example.com", An: "mira@example.com", Betreff: "falsch"}); c != 400 || !strings.Contains(x, "gehört nicht") {
		t.Errorf("fremder Absender: %d %s", c, x)
	}
	k.Weitere = "das ist keine Adresse"
	if k.pruefe() == nil {
		t.Error("unlesbare Adresse angenommen")
	}
}

func TestAlteDatenbankBekommtNeueSpalte(t *testing.T) {
	ordner := t.TempDir()
	alt := strings.Replace(schemaSQL, "  signatur TEXT NOT NULL DEFAULT '',\n  weitere TEXT NOT NULL DEFAULT ''\n", "  signatur TEXT NOT NULL DEFAULT ''\n", 1)
	if alt == schemaSQL {
		t.Fatal("Schema geändert, Test anpassen")
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(ordner, "mailr.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(alt + `INSERT INTO konten (besitzer,name,adresse,imap_host,imap_port,imap_tls,smtp_host,smtp_port,smtp_tls,nutzer,kennwort)
		VALUES ('lokal','Alt','alt@example.org','h',1,'tls','h',1,'tls','alt',x'00');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for range 2 { // auch der zweite Start muss gehen
		s, err := oeffneSpeicher(ordner)
		if err != nil {
			t.Fatal(err)
		}
		k, err := s.konten("besitzer=?", ich)
		if err != nil || len(k) != 1 || k[0].Name != "Alt" || k[0].Weitere != "" {
			t.Errorf("%+v %v", k, err)
		}
		if err := s.Zu(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAbmelden(t *testing.T) {
	for kopf, soll := range map[string]string{
		"<mailto:ab@x.example?subject=weg>, <https://x.example/ab?a=1&b=2>": "https://x.example/ab?a=1&b=2",
		"<mailto:ab@x.example?subject=weg>":                                 "mailto:ab@x.example?subject=weg",
		"<javascript:alert(1)>, <file:///etc/passwd>, <data:text/html,x>":   "",
		"<https://nutzer:kennwort@x.example/>":                              "",
		"https://x.example/ohne-klammern":                                   "",
		"<https:///ohne-host>, <mailto:>, <, >, <>":                         "",
	} {
		if ist := abmeldenAus(kopf); ist != soll {
			t.Errorf("%s: %q, erwartet %q", kopf, ist, soll)
		}
	}
}

func TestZaehlpixel(t *testing.T) {
	for s, soll := range map[string]int{
		`<img src="https://t.example/1.gif" width="1" height="1">`:                     1,
		`<IMG WIDTH=0 SRC=//t.example/x>`:                                              1,
		`<img src="http://t.example/x" style="max-height:1px;opacity:0">`:              1,
		`<img src="http://t.example/x" style="display: none">`:                         1,
		`<img src="https://t.example/logo.png" width="100" style="line-height:1">`:     0,
		`<img src="https://t.example/logo.png" style="height:100px;border-width:1px">`: 0,
		`<img src="cid:bild" width="1"><img src="data:image/gif;base64,xx" width=1>`:   0,
		`<p>kein Bild</p>`: 0,
	} {
		if ist := zaehlpixelIn(s); ist != soll {
			t.Errorf("%s: %d, erwartet %d", s, ist, soll)
		}
	}
	p := stelleAuf(t, beispiele()...)
	var d struct {
		Abmelden    string
		Zaehlpixel  int
		Html, Fremd bool
	}
	p.ruf("GET", "/api/mail/"+zahlText(p.eine("suppen").ID), nil, &d)
	if d.Abmelden != "https://kochkiste.example/ab?wer=1" || d.Zaehlpixel != 1 || !d.Html || !d.Fremd {
		t.Errorf("%+v", d)
	}
}

func TestZahlen(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	var z Zahlen
	if c := p.ruf("GET", "/api/zahlen", nil, &z); c != 200 {
		t.Fatal(c)
	}
	// 15 Beispiele: eines im Spam, eines gesendet
	if z.Empfangen != 13 || z.Gesendet != 1 || z.Ungelesen != 6 || z.Groesse == 0 {
		t.Errorf("%+v", z)
	}
	if z.Absender[0].Adresse != "mira@example.com" || z.Absender[0].Anzahl != 2 || z.Empfaenger[0].Name != "Mira Sommer" {
		t.Errorf("Ranglisten: %+v %+v", z.Absender, z.Empfaenger)
	}
	if z.GespraechLaenge != 3 || z.Gespraech != "Wanderung am Sonntag" {
		t.Errorf("Gespräch: %d %s", z.GespraechLaenge, z.Gespraech)
	}
	stunden, tage := 0, 0
	for _, n := range z.Stunden {
		stunden += n
	}
	for _, n := range z.Tage {
		tage += n
	}
	if stunden != 13 || tage != 13 {
		t.Errorf("Verteilung: %d und %d", stunden, tage)
	}
	if p.ruf("GET", "/api/zahlen?jahr=1999", nil, &z); z.Empfangen != 0 || len(z.Jahre) == 0 {
		t.Errorf("leeres Jahr: %+v", z)
	}
	fremd, err := p.a.zahlen("jemand anders", 0)
	if err != nil || fremd.Empfangen+fremd.Gesendet != 0 || len(fremd.Jahre) != 0 {
		t.Errorf("fremde Post gezählt: %+v %v", fremd, err)
	}
}
