package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/mail"
	"slices"
	"strings"
	"time"
)

// Konto ist ein Postfach. Jedes gehört genau einer angemeldeten Person.
type Konto struct {
	ID       uint32 `json:"id"`
	Besitzer string `json:"-"`
	Name     string `json:"name"`
	Adresse  string `json:"adresse"`
	Absender string `json:"absender"`
	IMAPHost string `json:"imapHost"`
	IMAPPort int    `json:"imapPort"`
	IMAPTLS  string `json:"imapTls"` // tls, starttls oder ohne
	SMTPHost string `json:"smtpHost"`
	SMTPPort int    `json:"smtpPort"`
	SMTPTLS  string `json:"smtpTls"`
	Nutzer   string `json:"nutzer"`
	// Kennwort kommt nur herein und wird nie ausgegeben.
	Kennwort string `json:"kennwort,omitempty"`
	Signatur string `json:"signatur"`
	// Weitere sind zusätzliche Absenderadressen des Postfachs, eine je Zeile,
	// auch als „Name <adresse>“.
	Weitere string `json:"weitere"`
}

// absender liefert alle Adressen, von denen aus dieses Postfach schreiben darf.
// Die erste ist die des Kontos.
func (k Konto) absender() ([]*mail.Address, error) {
	aus := []*mail.Address{{Name: k.Absender, Address: k.Adresse}}
	for z := range strings.SplitSeq(k.Weitere, "\n") {
		if z = strings.TrimSpace(z); z == "" {
			continue
		}
		l, err := leseAdressen(z)
		if err != nil {
			return nil, err
		}
		for _, a := range l {
			if slices.ContainsFunc(aus, func(b *mail.Address) bool { return strings.EqualFold(a.Address, b.Address) }) {
				continue
			}
			if a.Name == "" {
				a.Name = k.Absender
			}
			aus = append(aus, a)
		}
	}
	return aus, nil
}

// als gibt das Konto mit der gewählten Absenderadresse zurück. Fremde Adressen
// lehnt es ab.
func (k Konto) als(von string) (Konto, error) {
	if von == "" {
		return k, nil
	}
	l, err := k.absender()
	if err != nil {
		return k, err
	}
	for _, a := range l {
		if strings.EqualFold(a.Address, von) {
			k.Adresse, k.Absender = a.Address, a.Name
			return k, nil
		}
	}
	return k, errors.New("Diese Absenderadresse gehört nicht zum Postfach")
}

// Rollen der Ordner.
const (
	Eingang    = "eingang"
	Gesendet   = "gesendet"
	Entwuerfe  = "entwuerfe"
	Papierkorb = "papierkorb"
	Spam       = "spam"
	Archiv     = "archiv"
	Alle       = "alle"
)

type Ordner struct {
	ID        uint32 `json:"id"`
	Konto     uint32 `json:"konto"`
	Name      string `json:"name"`
	Trenner   string `json:"trenner"`
	Rolle     string `json:"rolle"`
	Mails     int    `json:"mails"`
	Ungelesen int    `json:"ungelesen"`

	besitzer             string
	uidvalidity, uidnext uint32
	modseq               uint64
}

const kontoSpalten = `id, besitzer, name, adresse, absender, imap_host, imap_port, imap_tls, smtp_host, smtp_port, smtp_tls, nutzer, kennwort, signatur, weitere`

func (s *Speicher) konten(wo string, werte ...any) ([]Konto, error) {
	z, err := s.db.Query("SELECT "+kontoSpalten+" FROM konten WHERE "+wo+" ORDER BY id", werte...)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	aus := []Konto{}
	for z.Next() {
		var k Konto
		var geheim []byte
		if err := z.Scan(&k.ID, &k.Besitzer, &k.Name, &k.Adresse, &k.Absender, &k.IMAPHost, &k.IMAPPort, &k.IMAPTLS,
			&k.SMTPHost, &k.SMTPPort, &k.SMTPTLS, &k.Nutzer, &geheim, &k.Signatur, &k.Weitere); err != nil {
			return nil, err
		}
		if k.Kennwort, err = s.entsiegle(geheim); err != nil {
			k.Kennwort = "" // Anmeldung scheitert dann mit verständlicher Meldung
		}
		aus = append(aus, k)
	}
	return aus, z.Err()
}

var errFehlt = errors.New("nicht gefunden")

func (s *Speicher) konto(besitzer string, id uint32) (Konto, error) {
	k, err := s.konten("id=? AND besitzer=?", id, besitzer)
	if err != nil {
		return Konto{}, err
	}
	if len(k) == 0 {
		return Konto{}, errFehlt
	}
	return k[0], nil
}

func (k *Konto) pruefe() error {
	k.Adresse = strings.TrimSpace(k.Adresse)
	k.Name = strings.TrimSpace(k.Name)
	if k.Name == "" {
		k.Name = k.Adresse
	}
	if k.Nutzer == "" {
		k.Nutzer = k.Adresse
	}
	if !strings.Contains(k.Adresse, "@") {
		return errors.New("Die E-Mail-Adresse fehlt")
	}
	if k.IMAPHost == "" || k.SMTPHost == "" {
		return errors.New("IMAP- und SMTP-Server angeben")
	}
	for _, t := range []string{k.IMAPTLS, k.SMTPTLS} {
		if !slices.Contains([]string{"tls", "starttls", "ohne"}, t) {
			return errors.New("Verschlüsselung muss tls, starttls oder ohne sein")
		}
	}
	for _, p := range []int{k.IMAPPort, k.SMTPPort} {
		if p < 1 || p > 65535 {
			return errors.New("Der Port ist ungültig")
		}
	}
	if strings.ContainsAny(k.Adresse+k.Absender, "\r\n") {
		return errors.New("Absender enthält einen Zeilenumbruch")
	}
	k.Weitere = strings.TrimSpace(k.Weitere)
	if len(k.Weitere) > 4000 {
		return errors.New("Zu viele weitere Adressen")
	}
	_, err := k.absender()
	return err
}

func (s *Speicher) speichereKonto(k *Konto) error {
	geheim := s.versiegle(k.Kennwort)
	if k.ID == 0 {
		return s.db.QueryRow(`INSERT INTO konten (besitzer, name, adresse, absender, imap_host, imap_port, imap_tls, smtp_host, smtp_port, smtp_tls, nutzer, kennwort, signatur, weitere)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`, k.Besitzer, k.Name, k.Adresse, k.Absender, k.IMAPHost, k.IMAPPort, k.IMAPTLS,
			k.SMTPHost, k.SMTPPort, k.SMTPTLS, k.Nutzer, geheim, k.Signatur, k.Weitere).Scan(&k.ID)
	}
	_, err := s.db.Exec(`UPDATE konten SET name=?, adresse=?, absender=?, imap_host=?, imap_port=?, imap_tls=?, smtp_host=?, smtp_port=?, smtp_tls=?,
		nutzer=?, kennwort=?, signatur=?, weitere=? WHERE id=? AND besitzer=?`, k.Name, k.Adresse, k.Absender, k.IMAPHost, k.IMAPPort, k.IMAPTLS,
		k.SMTPHost, k.SMTPPort, k.SMTPTLS, k.Nutzer, geheim, k.Signatur, k.Weitere, k.ID, k.Besitzer)
	return err
}

// loescheKonto entfernt das Konto nur hier, auf dem Server bleibt alles.
func (s *Speicher) loescheKonto(id uint32) error {
	ids, err := s.ids("SELECT id FROM mails WHERE konto=?", id)
	if err != nil {
		return err
	}
	if err := s.loesche(ids); err != nil {
		return err
	}
	// Selbst angelegte Termine bleiben, die aus der Post dieses Postfachs gehen mit.
	if _, err = s.db.Exec("DELETE FROM termine WHERE konto=? AND inhalt->>'quelle'='mail'", id); err != nil {
		return err
	}
	_, err = s.db.Exec("DELETE FROM konten WHERE id=?", id)
	return err
}

func (s *Speicher) ordner(wo string, werte ...any) ([]Ordner, error) {
	z, err := s.db.Query(`SELECT o.id, o.konto, o.name, o.trenner, o.rolle, o.uidvalidity, o.uidnext, o.modseq, k.besitzer,
		COALESCE(z.n,0), COALESCE(z.u,0) FROM ordner o JOIN konten k ON k.id=o.konto
		LEFT JOIN (SELECT ordner, COUNT(*) n, SUM(marken&1=0) u FROM mails GROUP BY ordner) z ON z.ordner=o.id
		WHERE `+wo+` ORDER BY o.konto, CASE o.rolle WHEN 'eingang' THEN 0 WHEN 'entwuerfe' THEN 1 WHEN 'gesendet' THEN 2 WHEN 'archiv' THEN 3
		WHEN 'spam' THEN 4 WHEN 'papierkorb' THEN 5 WHEN 'alle' THEN 6 ELSE 7 END, o.name COLLATE NOCASE`, werte...)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	aus := []Ordner{}
	for z.Next() {
		var o Ordner
		if err := z.Scan(&o.ID, &o.Konto, &o.Name, &o.Trenner, &o.Rolle, &o.uidvalidity, &o.uidnext, &o.modseq, &o.besitzer, &o.Mails, &o.Ungelesen); err != nil {
			return nil, err
		}
		aus = append(aus, o)
	}
	return aus, z.Err()
}

func (s *Speicher) einOrdner(besitzer string, id uint32) (Ordner, error) {
	o, err := s.ordner("o.id=? AND k.besitzer=?", id, besitzer)
	if err != nil {
		return Ordner{}, err
	}
	if len(o) == 0 {
		return Ordner{}, errFehlt
	}
	return o[0], nil
}

// ---------- Mail aus der Datenbank ----------

type Mail struct {
	ID      uint32 `json:"id"`
	Konto   uint32 `json:"konto"`
	Ordner  uint32 `json:"ordner"`
	Datum   int64  `json:"datum"`
	Marken  uint8  `json:"marken"`
	Groesse int64  `json:"groesse"`
	Betreff string `json:"betreff"`
	Von     string `json:"von"`
	An      string `json:"an"`
	Cc      string `json:"cc"`

	hash, kennung, text string
	uid                 uint32
	strang              int64
}

// mails liest Mails des Besitzers in der Reihenfolge der IDs aus der Suche.
func (s *Speicher) mails(besitzer string, ids []uint32) ([]Mail, error) {
	if len(ids) == 0 {
		return []Mail{}, nil
	}
	werte := []any{besitzer}
	for _, id := range ids {
		werte = append(werte, id)
	}
	z, err := s.db.Query(`SELECT m.id, m.konto, m.ordner, m.datum, m.marken, m.groesse, m.betreff, m.von, m.an, m.cc, m.hash, m.kennung, m.uid, m.strang,
		COALESCE(t.text,'') FROM mails m JOIN konten k ON k.id=m.konto LEFT JOIN texte t ON t.mail=m.id
		WHERE k.besitzer=? AND m.id IN (?`+strings.Repeat(",?", len(ids)-1)+")", werte...)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	nach := map[uint32]Mail{}
	for z.Next() {
		var m Mail
		if err := z.Scan(&m.ID, &m.Konto, &m.Ordner, &m.Datum, &m.Marken, &m.Groesse, &m.Betreff, &m.Von, &m.An, &m.Cc,
			&m.hash, &m.kennung, &m.uid, &m.strang, &m.text); err != nil {
			return nil, err
		}
		nach[m.ID] = m
	}
	aus := make([]Mail, 0, len(ids))
	for _, id := range ids {
		if m, ok := nach[id]; ok {
			aus = append(aus, m)
			delete(nach, id)
		}
	}
	return aus, z.Err()
}

func (s *Speicher) mail(besitzer string, id uint32) (Mail, error) {
	m, err := s.mails(besitzer, []uint32{id})
	if err != nil {
		return Mail{}, err
	}
	if len(m) == 0 {
		return Mail{}, errFehlt
	}
	return m[0], nil
}

// ---------- Servereinstellungen vorschlagen ----------

var anbieter = map[string][2]string{
	"gmail.com": {"imap.gmail.com", "smtp.gmail.com"}, "googlemail.com": {"imap.gmail.com", "smtp.gmail.com"},
	"gmx.de": {"imap.gmx.net", "mail.gmx.net"}, "gmx.net": {"imap.gmx.net", "mail.gmx.net"}, "gmx.at": {"imap.gmx.net", "mail.gmx.net"},
	"web.de": {"imap.web.de", "smtp.web.de"}, "t-online.de": {"secureimap.t-online.de", "securesmtp.t-online.de"},
	"icloud.com": {"imap.mail.me.com", "smtp.mail.me.com"}, "me.com": {"imap.mail.me.com", "smtp.mail.me.com"},
	"posteo.de": {"posteo.de", "posteo.de"}, "mailbox.org": {"imap.mailbox.org", "smtp.mailbox.org"},
	"arcor.de": {"imap.vodafonemail.de", "smtp.vodafonemail.de"}, "vodafonemail.de": {"imap.vodafonemail.de", "smtp.vodafonemail.de"},
	"freenet.de": {"mx.freenet.de", "mx.freenet.de"},
}

// vorschlag rät die Server zu einer Adresse: bekannte Anbieter, dann die
// SRV-Einträge der Domain (RFC 6186), sonst imap. und smtp. davor.
func vorschlag(ctx context.Context, mailadresse string) (Konto, string) {
	_, domain, _ := strings.Cut(strings.ToLower(strings.TrimSpace(mailadresse)), "@")
	k := Konto{Adresse: mailadresse, Nutzer: mailadresse, IMAPPort: 993, IMAPTLS: "tls", SMTPPort: 465, SMTPTLS: "tls"}
	hinweis := ""
	if domain == "" {
		return k, hinweis
	}
	if a, ok := anbieter[domain]; ok {
		k.IMAPHost, k.SMTPHost = a[0], a[1]
		switch a[0] {
		case "imap.gmail.com":
			hinweis = "Google verlangt ein App-Passwort: im Google-Konto unter Sicherheit die Bestätigung in zwei Schritten einschalten, dann unter „App-Passwörter“ eines anlegen."
		case "imap.mail.me.com":
			hinweis = "Apple verlangt ein anwendungsspezifisches Passwort von account.apple.com."
			k.SMTPPort, k.SMTPTLS = 587, "starttls"
		case "imap.gmx.net", "imap.web.de":
			hinweis = "IMAP muss in den Einstellungen des Postfachs erst eingeschaltet werden."
		}
		return k, hinweis
	}
	k.IMAPHost, k.SMTPHost = "imap."+domain, "smtp."+domain
	ctx, ab := context.WithTimeout(ctx, 4*time.Second)
	defer ab()
	srv := func(dienst string) (string, int, bool) {
		_, e, err := net.DefaultResolver.LookupSRV(ctx, dienst, "tcp", domain)
		if err != nil || len(e) == 0 || e[0].Target == "." {
			return "", 0, false
		}
		return strings.TrimSuffix(e[0].Target, "."), int(e[0].Port), true
	}
	if h, p, ok := srv("imaps"); ok {
		k.IMAPHost, k.IMAPPort = h, p
	}
	if h, p, ok := srv("submissions"); ok {
		k.SMTPHost, k.SMTPPort = h, p
	} else if h, p, ok := srv("submission"); ok {
		k.SMTPHost, k.SMTPPort, k.SMTPTLS = h, p, "starttls"
	}
	return k, hinweis
}

func nichtDa(err error) bool { return errors.Is(err, errFehlt) || errors.Is(err, sql.ErrNoRows) }
