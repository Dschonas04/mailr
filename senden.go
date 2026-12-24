package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"time"

	gomail "github.com/emersion/go-message/mail"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// Brief ist eine Mail, die geschrieben wird, auch als Entwurf.
type Brief struct {
	Konto   uint32 `json:"konto"`
	Von     string `json:"von,omitempty"` // eine der Adressen des Kontos, leer: die erste
	An      string `json:"an"`
	Cc      string `json:"cc"`
	Bcc     string `json:"bcc"`
	Betreff string `json:"betreff"`
	Text    string `json:"text"`
	// Antwort ist die Mail, auf die geantwortet wird, Weiter die weitergeleitete.
	Antwort uint32 `json:"antwort,omitempty"`
	Weiter  uint32 `json:"weiter,omitempty"`
	// WeiterAnhaenge sind die Teile der weitergeleiteten Mail, die mitgehen.
	WeiterAnhaenge []int     `json:"weiterAnhaenge,omitempty"`
	Dateien        []Beilage `json:"-"`
	// Verschluesselt mit OpenPGP, dann immer auch unterschrieben.
	Verschluesselt bool `json:"verschluesselt,omitempty"`
	Unterschrieben bool `json:"unterschrieben,omitempty"`
	// Kalender ist eine Einladung, Antwort oder Absage, Methode ihre Art.
	Kalender string `json:"-"`
	Methode  string `json:"-"`
}

type Beilage struct {
	Name, Typ string
	Inhalt    []byte
}

func leseAdressen(s string) ([]*gomail.Address, error) {
	s = strings.Trim(strings.ReplaceAll(s, ";", ","), ", \t\n")
	if s == "" {
		return nil, nil
	}
	l, err := mail.ParseAddressList(s)
	if err != nil {
		return nil, fmt.Errorf("Adresse nicht verstanden: %s", s)
	}
	return l, nil
}

// baue macht aus dem Brief eine fertige Mail und die Liste aller Empfänger.
func (b Brief) baue(k Konto, bezug *Nachricht) (roh []byte, empfaenger []string, err error) {
	var h gomail.Header
	h.SetDate(time.Now())
	h.SetAddressList("From", []*gomail.Address{{Name: k.Absender, Address: k.Adresse}})
	for _, z := range []struct{ kopf, wert string }{{"To", b.An}, {"Cc", b.Cc}, {"", b.Bcc}} {
		l, err := leseAdressen(z.wert)
		if err != nil {
			return nil, nil, err
		}
		if z.kopf != "" && len(l) > 0 { // Bcc steht nie in der Mail
			h.SetAddressList(z.kopf, l)
		}
		for _, a := range l {
			empfaenger = append(empfaenger, a.Address)
		}
	}
	if len(empfaenger) == 0 {
		return nil, nil, errors.New("Es fehlt ein Empfänger")
	}
	h.SetSubject(strings.Join(strings.Fields(b.Betreff), " "))
	_, domain, _ := strings.Cut(k.Adresse, "@")
	if err := h.GenerateMessageIDWithHostname(domain); err != nil {
		return nil, nil, err
	}
	if bezug != nil && bezug.Kennung != "" {
		h.SetMsgIDList("In-Reply-To", []string{bezug.Kennung})
		h.SetMsgIDList("References", append(bezug.Bezuege[:len(bezug.Bezuege):len(bezug.Bezuege)], bezug.Kennung))
	}
	h.Set("User-Agent", "Mailr")
	var aus bytes.Buffer
	text := strings.ReplaceAll(strings.ReplaceAll(b.Text, "\r\n", "\n"), "\n", "\r\n")
	schreibe := func(w io.WriteCloser, inhalt []byte) error {
		if _, err := w.Write(inhalt); err != nil {
			return err
		}
		return w.Close()
	}
	if b.Kalender != "" {
		// Als zweite Fassung des Textes erkennen Outlook und Gmail die Einladung.
		iw, err := gomail.CreateInlineWriter(&aus, h)
		if err != nil {
			return nil, nil, err
		}
		for _, t := range []struct {
			typ, inhalt string
			param       map[string]string
		}{{"text/plain", text, map[string]string{"charset": "utf-8"}}, {"text/calendar", b.Kalender, map[string]string{"charset": "utf-8", "method": b.Methode}}} {
			var th gomail.InlineHeader
			th.SetContentType(t.typ, t.param)
			w, err := iw.CreatePart(th)
			if err != nil {
				return nil, nil, err
			}
			if err := schreibe(w, []byte(t.inhalt)); err != nil {
				return nil, nil, err
			}
		}
		if err := iw.Close(); err != nil {
			return nil, nil, err
		}
		return aus.Bytes(), empfaenger, nil
	}
	if len(b.Dateien) == 0 {
		h.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		w, err := gomail.CreateSingleInlineWriter(&aus, h)
		if err != nil {
			return nil, nil, err
		}
		err = schreibe(w, []byte(text))
		return aus.Bytes(), empfaenger, err
	}
	mw, err := gomail.CreateWriter(&aus, h)
	if err != nil {
		return nil, nil, err
	}
	var th gomail.InlineHeader
	th.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
	w, err := mw.CreateSingleInline(th)
	if err != nil {
		return nil, nil, err
	}
	if err := schreibe(w, []byte(text)); err != nil {
		return nil, nil, err
	}
	for _, d := range b.Dateien {
		var ah gomail.AttachmentHeader
		if d.Typ == "" || strings.ContainsAny(d.Typ, "\r\n") {
			d.Typ = "application/octet-stream"
		}
		ah.Set("Content-Type", d.Typ)
		ah.SetFilename(strings.NewReplacer("\r", "", "\n", "").Replace(d.Name))
		w, err := mw.CreateAttachment(ah)
		if err != nil {
			return nil, nil, err
		}
		if err := schreibe(w, d.Inhalt); err != nil {
			return nil, nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, nil, err
	}
	return aus.Bytes(), empfaenger, nil
}

func smtpVerbinde(ctx context.Context, k Konto) (*smtp.Client, error) {
	ziel := net.JoinHostPort(k.SMTPHost, strconv.Itoa(k.SMTPPort))
	conf := &tls.Config{ServerName: k.SMTPHost, MinVersion: tls.VersionTLS12}
	var c *smtp.Client
	var err error
	roh, err := waehler().DialContext(ctx, "tcp", ziel)
	if err != nil {
		return nil, fmt.Errorf("%s nicht erreichbar: %w", ziel, err)
	}
	_ = roh.SetDeadline(time.Now().Add(30 * time.Second))
	switch k.SMTPTLS {
	case "ohne":
		c = smtp.NewClient(roh)
	case "starttls":
		if c, err = smtp.NewClientStartTLS(roh, conf); err != nil {
			roh.Close()
			return nil, err
		}
	default:
		c = smtp.NewClient(tls.Client(roh, conf))
	}
	var a sasl.Client = sasl.NewPlainClient("", k.Nutzer, k.Kennwort)
	if !c.SupportsAuth("PLAIN") && c.SupportsAuth("LOGIN") {
		a = sasl.NewLoginClient(k.Nutzer, k.Kennwort)
	}
	if err := c.Auth(a); err != nil {
		c.Close()
		return nil, fmt.Errorf("SMTP: %w: %w", errAnmeldung, err)
	}
	_ = roh.SetDeadline(time.Now().Add(10 * time.Minute))
	return c, nil
}

func versende(ctx context.Context, k Konto, roh []byte, an []string) error {
	c, err := smtpVerbinde(ctx, k)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SendMail(k.Adresse, an, bytes.NewReader(roh)); err != nil {
		return fmt.Errorf("Der Server hat die Mail nicht angenommen: %w", err)
	}
	_ = c.Quit()
	return nil
}

// legtSelbstAb: diese Anbieter kopieren Gesendetes von allein in den Ordner.
func legtSelbstAb(k Konto) bool {
	return strings.HasSuffix(k.SMTPHost, ".gmail.com") || strings.HasSuffix(k.SMTPHost, ".office365.com")
}
