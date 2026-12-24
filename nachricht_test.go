package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHTMLWirdEntschaerft(t *testing.T) {
	for _, s := range []string{
		`<script>alert(1)</script>`, `<img src=x onerror=alert(1)>`, `<a href="javascript:alert(1)">x</a>`, `<a href=" JaVaScRiPt:alert(1)">x</a>`,
		`<iframe src="https://b.example"></iframe>`, `<object data="x"></object>`, `<form action="https://b.example"><input name=p></form>`,
		`<svg onload=alert(1)><script>alert(1)</script></svg>`, `<math><mtext><script>alert(1)</script></mtext></math>`, `<meta http-equiv=refresh content="0;url=https://b.example">`,
		`<base href="https://b.example">`, `<link rel=stylesheet href="https://b.example/x.css">`, `<div onclick="alert(1)">x</div>`, `<a href="data:text/html,<script>alert(1)</script>">x</a>`,
		`<noscript><p title="</noscript><img src=x onerror=alert(1)>"></noscript>`, `<form><div><form><img src=x onerror=alert(1)></form></div></form>`, `<img src="javascript:alert(1)">`,
		`<template><script>alert(1)</script></template>`, `<!--><script>alert(1)</script>-->`, `<body onload=alert(1)>`, `<button formaction=javascript:alert(1)>x</button>`,
	} {
		aus, _ := saeubereHTML(s, func(string) string { return "" })
		klein := strings.ToLower(aus)
		for _, boese := range []string{"<script", "javascript:", " onerror", " onload", " onclick", "<iframe", "<object", "<form", "<input", "<svg", "<meta", "<base", "<link", "data:text", "<button", "<template"} {
			if strings.Contains(klein, boese) {
				t.Errorf("%s\n  ließ %q durch: %s", s, boese, aus)
			}
		}
	}
	aus, fremd := saeubereHTML(`<style>p{color:red}</style><form><p style="color:blue">Text <b>fett</b></p></form><a href="https://a.example/?a=1&b=2">Link</a>`, nil)
	for _, muss := range []string{"color:red", "color:blue", "<b>fett</b>", `href="https://a.example/?a=1&amp;b=2"`, `rel="noopener noreferrer"`} {
		if !strings.Contains(aus, muss) {
			t.Errorf("%q fehlt in %s", muss, aus)
		}
	}
	if fremd {
		t.Error("ohne Bilder als fremd gemeldet")
	}
	for _, s := range []string{`<img src="https://b.example/1.gif">`, `<img src="//b.example/1.gif">`, `<td style="background:url('https://b.example/x')">`, `<style>a{background:url(//b.example)}</style>`} {
		if _, fremd := saeubereHTML(s, nil); !fremd && !strings.HasPrefix(s, "<td") {
			t.Errorf("fremdes Bild nicht erkannt: %s", s)
		}
	}
}

func TestKopfzeilenDesRahmens(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	hol := func(weg string) http.Header {
		a, err := http.Get(p.web.URL + weg)
		if err != nil {
			t.Fatal(err)
		}
		a.Body.Close()
		if a.StatusCode != 200 {
			t.Fatalf("%s: %d", weg, a.StatusCode)
		}
		return a.Header
	}
	m := "/api/mail/" + zahlText(p.eine("gaming-monitor").ID)
	csp := hol(m + "/html").Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "sandbox") || strings.Contains(csp, "https:") || strings.Contains(csp, "allow-scripts") {
		t.Errorf("CSP: %s", csp)
	}
	if csp := hol(m + "/html?bilder=1").Get("Content-Security-Policy"); !strings.Contains(csp, "img-src data: https:") {
		t.Errorf("CSP mit Bildern: %s", csp)
	}
	k := hol(m + "/anhang/3")
	if !strings.HasPrefix(k.Get("Content-Disposition"), "attachment") || k.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("Anhang: %v", k)
	}
}

func TestSchwierigeMails(t *testing.T) {
	z := func(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }
	for name, f := range map[string]struct {
		roh   string
		prüfe func(n Nachricht) bool
	}{
		"latin1":       {"Subject: =?iso-8859-1?Q?Gr=FC=DFe?=\nContent-Type: text/plain; charset=iso-8859-1\n\nsch\xf6n", func(n Nachricht) bool { return n.Betreff == "Grüße" && n.Text == "schön" }},
		"windows-1252": {"Subject: x\nContent-Type: text/plain; charset=windows-1252\nContent-Transfer-Encoding: quoted-printable\n\n5=80", func(n Nachricht) bool { return n.Text == "5€" }},
		"ohne Kopf":    {"einfach nur Text ohne alles", func(n Nachricht) bool { return true }},
		"leer":         {"", func(n Nachricht) bool { return n.Text == "" }},
		"abgebrochen":  {"Subject: halb\nContent-Type: multipart/mixed; boundary=a\n\n--a\nContent-Type: text/plain\n\nder Anfang", func(n Nachricht) bool { return n.Betreff == "halb" && strings.Contains(n.Text, "der Anfang") }},
		"ohne Grenze":  {"Subject: g\nContent-Type: multipart/mixed\n\ntext", func(n Nachricht) bool { return n.Betreff == "g" }},
		"unbekannt":    {"Subject: u\nContent-Type: text/plain; charset=gibtsnicht\n\nhallo", func(n Nachricht) bool { return n.Betreff == "u" && strings.Contains(n.Text, "hallo") }},
		"nur HTML": {"Subject: h\nContent-Type: text/html\n\n<style>x{}</style><p>Guten&nbsp;Tag</p><p>Zeile &amp; zwei</p>", func(n Nachricht) bool {
			return n.Text == "Guten Tag\n\nZeile & zwei" || n.Text == "Guten Tag\nZeile & zwei"
		}},
		"boeser Name":   {"Subject: b\nContent-Type: application/x; name=\"../../etc/passwd\"\n\nx", func(n Nachricht) bool { return len(n.Anhaenge) == 1 && n.Anhaenge[0].Name == "passwd" }},
		"Nullbytes":     {"Subject: n\n\na\x00b", func(n Nachricht) bool { return n.Text == "ab" }},
		"tief genistet": {strings.Repeat("Content-Type: multipart/mixed; boundary=a\n\n--a\n", 200) + "\nx", func(Nachricht) bool { return true }},
	} {
		if n := liesNachricht(z(f.roh)); !f.prüfe(n) {
			t.Errorf("%s: %+v", name, n)
		}
	}
}

// Ein Bild, tausendmal eingebunden, darf den Speicher nicht füllen.
func TestVieleGleicheBilder(t *testing.T) {
	bild := strings.Repeat("A", 1<<20)
	roh := "Content-Type: multipart/related; boundary=g\r\n\r\n--g\r\nContent-Type: text/html\r\n\r\n" + strings.Repeat(`<img src="cid:b">`, 5000) +
		"\r\n--g\r\nContent-Type: image/png\r\nContent-Id: <b>\r\n\r\n" + bild + "\r\n--g--\r\n"
	s, _ := htmlMitBildern([]byte(roh), liesNachricht([]byte(roh)))
	if len(s) > maxBilder+1<<20 || !strings.Contains(s, "data:image/png;base64,") {
		t.Errorf("%d Bytes", len(s))
	}
}

func TestVorschlag(t *testing.T) {
	k, hinweis := vorschlag(t.Context(), "a@gmail.com")
	if k.IMAPHost != "imap.gmail.com" || !strings.Contains(hinweis, "App-Passwort") {
		t.Errorf("%+v %s", k, hinweis)
	}
}

func FuzzNachricht(f *testing.F) {
	for _, b := range beispiele() {
		f.Add([]byte(b.roh()))
	}
	f.Fuzz(func(t *testing.T, roh []byte) {
		beginn := time.Now()
		n := liesNachricht(roh)
		htmlMitBildern(roh, n)
		for _, a := range n.Anhaenge {
			if _, _, ok := holeAnhang(roh, a.Nr); !ok {
				t.Errorf("Anhang %d gelistet, aber nicht lesbar", a.Nr)
			}
		}
		if time.Since(beginn) > 5*time.Second {
			t.Error("zu langsam")
		}
	})
}
