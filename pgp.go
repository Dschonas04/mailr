package main

import (
	"bytes"
	"cmp"
	"crypto"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	pgperr "github.com/ProtonMail/go-crypto/openpgp/errors"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"
)

// OpenPGP nach RFC 3156. Private Schlüssel liegen wie die Passwörter
// verschlüsselt in der Datenbank. Entschlüsselt wird nur zum Anzeigen: im
// Suchindex, in der Datenbank und beim KI-Zugang bleiben solche Mails zu.

const maxKlartext = 64 << 20

func pgpKonfig() *packet.Config {
	grenze := int64(maxKlartext)
	return &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA, Curve: packet.Curve25519, DefaultHash: crypto.SHA256, DefaultCipher: packet.CipherAES256, MaxDecompressedMessageSize: &grenze}
}

// Schluessel beschreibt einen Schlüssel für die Oberfläche.
type Schluessel struct {
	ID         uint32   `json:"id"`
	Name       string   `json:"name"`
	Adressen   []string `json:"adressen"`
	Fingerabdr string   `json:"fingerabdruck"`
	Eigen      bool     `json:"eigen"`
	Geprueft   bool     `json:"geprueft"` // Fingerabdruck verglichen
	Abgelaufen bool     `json:"abgelaufen"`
	Entstanden int64    `json:"entstanden"`
	ohneGeheim bool     // der geheime Teil ließ sich nicht öffnen
	e          *openpgp.Entity
}

func fingerabdruck(e *openpgp.Entity) string {
	return strings.ToUpper(hex.EncodeToString(e.PrimaryKey.Fingerprint))
}

func schluesselAus(e *openpgp.Entity) Schluessel {
	s := Schluessel{Fingerabdr: fingerabdruck(e), Entstanden: e.PrimaryKey.CreationTime.Unix(), Adressen: []string{}, e: e}
	for _, i := range e.Identities {
		if i.UserId != nil && i.UserId.Email != "" && len(s.Adressen) < 50 {
			if a := strings.ToLower(gueltig(i.UserId.Email)); !slices.Contains(s.Adressen, a) {
				s.Adressen = append(s.Adressen, a)
			}
		}
	}
	slices.Sort(s.Adressen)
	if i := e.PrimaryIdentity(); i != nil && i.UserId != nil {
		s.Name = kuerze(gueltig(i.UserId.Name), 200)
	}
	_, ok := e.EncryptionKey(time.Now())
	s.Abgelaufen = !ok
	return s
}

func (s *Speicher) schluessel(besitzer string) ([]Schluessel, error) {
	z, err := s.db.Query("SELECT id, oeffentlich, geheim, geprueft FROM pgp WHERE besitzer=? ORDER BY geheim IS NULL, geprueft DESC, id DESC", besitzer)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	aus := []Schluessel{}
	for z.Next() {
		var id uint32
		var offen, geheim []byte
		var geprueft bool
		if err := z.Scan(&id, &offen, &geheim, &geprueft); err != nil {
			return nil, err
		}
		roh, zu := offen, false
		if geheim != nil {
			if klar, err := s.entsiegle(geheim); err == nil {
				roh = []byte(klar)
			} else {
				zu = true
			}
		}
		e, err := openpgp.ReadEntity(packet.NewReader(bytes.NewReader(roh)))
		if err != nil {
			continue
		}
		k := schluesselAus(e)
		k.ID, k.Eigen, k.Geprueft, k.ohneGeheim = id, geheim != nil, geprueft, zu
		aus = append(aus, k)
	}
	return aus, z.Err()
}

func (s *Speicher) speichereSchluessel(besitzer string, e *openpgp.Entity, geprueft bool) error {
	var offen, geheim bytes.Buffer
	if err := e.Serialize(&offen); err != nil {
		return err
	}
	var siegel []byte
	if e.PrivateKey != nil {
		if err := e.SerializePrivateWithoutSigning(&geheim, nil); err != nil {
			return err
		}
		siegel = s.versiegle(geheim.String())
		geprueft = true
	}
	// Ein geheimer Schlüssel geht nie durch das Einlesen des öffentlichen verloren.
	_, err := s.db.Exec(`INSERT INTO pgp (besitzer, fingerabdruck, oeffentlich, geheim, geprueft) VALUES (?,?,?,?,?) ON CONFLICT (besitzer, fingerabdruck)
		DO UPDATE SET oeffentlich=CASE WHEN geheim IS NULL OR excluded.geheim IS NOT NULL THEN excluded.oeffentlich ELSE oeffentlich END,
		geheim=COALESCE(excluded.geheim, geheim), geprueft=MAX(geprueft, excluded.geprueft)`,
		besitzer, fingerabdruck(e), offen.Bytes(), siegel, geprueft)
	return err
}

func fuerAdresse(l []Schluessel, adr string, eigen bool) *Schluessel {
	for i := range l { // geprüfte zuerst, dann neue
		if s := &l[i]; (s.Eigen || !eigen) && !s.Abgelaufen && !(eigen && s.ohneGeheim) && slices.Contains(s.Adressen, strings.ToLower(adr)) {
			return s
		}
	}
	return nil
}

func ring(l []Schluessel) openpgp.EntityList {
	var r openpgp.EntityList
	for _, s := range l {
		r = append(r, s.e)
	}
	return r
}

// ---------- Mails zerlegen ----------

// teileKopf trennt Kopf und Inhalt, ohne ein Byte zu ändern: an den Bytes
// hängt die Unterschrift.
func teileKopf(roh []byte) (felder []string, inhalt []byte) {
	i, l := bytes.Index(roh, []byte("\r\n\r\n")), 4
	if j := bytes.Index(roh, []byte("\n\n")); i < 0 || j >= 0 && j < i {
		i, l = j, 2
	}
	kopf := roh
	if i >= 0 {
		kopf, inhalt = roh[:i], roh[i+l:]
	}
	for z := range strings.SplitSeq(string(kopf), "\n") {
		z = strings.TrimSuffix(z, "\r")
		if len(felder) > 0 && z != "" && (z[0] == ' ' || z[0] == '\t') {
			felder[len(felder)-1] += "\r\n" + z
		} else if z != "" {
			felder = append(felder, z)
		}
	}
	return felder, inhalt
}

func feldname(f string) string {
	n, _, _ := strings.Cut(f, ":")
	return strings.ToLower(strings.TrimSpace(n))
}

// setzeEin baut aus dem äußeren Kopf und dem geschützten inneren Teil eine
// Mail. Vom Inneren gilt nur, was den Inhalt beschreibt, und der Betreff.
func setzeEin(aussen []string, innen []byte) []byte {
	kopf, inhalt := teileKopf(innen)
	var b bytes.Buffer
	betreff := slices.ContainsFunc(kopf, func(f string) bool { return feldname(f) == "subject" })
	for _, f := range aussen {
		if n := feldname(f); strings.HasPrefix(n, "content-") || n == "mime-version" || n == "subject" && betreff {
			continue
		}
		b.WriteString(f + "\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	for _, f := range kopf {
		if n := feldname(f); strings.HasPrefix(n, "content-") || n == "subject" {
			b.WriteString(f + "\r\n")
		}
	}
	b.WriteString("\r\n")
	b.Write(inhalt)
	return b.Bytes()
}

func artVon(felder []string) (string, map[string]string) {
	for _, f := range felder {
		if feldname(f) == "content-type" {
			_, w, _ := strings.Cut(f, ":")
			t, p, err := mime.ParseMediaType(strings.ReplaceAll(strings.TrimSpace(w), "\r\n", ""))
			if err == nil {
				return t, p
			}
		}
	}
	return "text/plain", nil
}

// rohTeile schneidet die Teile einer mehrteiligen Mail aus, Byte für Byte.
func rohTeile(inhalt []byte, grenze string) [][]byte {
	if grenze == "" {
		return nil
	}
	var aus [][]byte
	strich := []byte("--" + grenze)
	beginn := -1
	for i := 0; i <= len(inhalt); {
		ende := bytes.IndexByte(inhalt[i:], '\n')
		naechste := len(inhalt) + 1
		z := inhalt[i:]
		if ende >= 0 {
			z, naechste = inhalt[i:i+ende], i+ende+1
		}
		if bytes.HasPrefix(z, strich) {
			rest := strings.TrimRight(string(z[len(strich):]), " \t\r")
			if rest == "" || rest == "--" {
				if beginn >= 0 {
					t := inhalt[beginn:max(beginn, i)]
					t = bytes.TrimSuffix(t, []byte("\n")) // gehört zur Grenze
					aus = append(aus, bytes.TrimSuffix(t, []byte("\r")))
				}
				if rest == "--" || len(aus) > 100 {
					return aus
				}
				beginn = naechste
			}
		}
		i = naechste
	}
	return aus
}

func klartextTeil(roh []byte) []byte {
	e, err := message.Read(bytes.NewReader(roh))
	if e == nil || err != nil && !message.IsUnknownCharset(err) {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(e.Body, maxKlartext))
	return b
}

// ---------- Lesen ----------

// PGPStand sagt, wie eine Mail geschützt war.
type PGPStand struct {
	Verschluesselt bool   `json:"verschluesselt"`
	Fehler         string `json:"fehler,omitempty"` // warum sie sich nicht öffnen ließ
	// Unterschrift: leer (keine), gut, fremd (gültig, aber nicht vom Absender),
	// unbekannt (Schlüssel fehlt) oder falsch.
	Unterschrift string `json:"unterschrift"`
	Geprueft     bool   `json:"geprueft"`
	Schluessel   string `json:"schluessel,omitempty"` // Fingerabdruck oder Kennung
}

// kopfVon schneidet den Inhalt ab, für alles, was nur den Kopf braucht.
func kopfVon(roh []byte) []byte {
	_, inhalt := teileKopf(roh)
	return roh[:len(roh)-len(inhalt)]
}

// einAbsender ist die Adresse aus From. Bei mehreren From-Zeilen oder Adressen
// ist sie leer: sonst gälte die Unterschrift für die eine und angezeigt würde
// die andere.
func einAbsender(roh []byte) string {
	kopf, _ := teileKopf(roh)
	n := 0
	for _, f := range kopf {
		if feldname(f) == "from" {
			n++
		}
	}
	h := gomail.Header{Header: oeffne(roh).Header}
	l, err := h.AddressList("From")
	if err != nil || n != 1 || len(l) != 1 {
		return ""
	}
	adr := strings.ToLower(l[0].Address)
	// Die Oberfläche liest den entschlüsselten Kopf. Ein Name wie „Ada
	// <ada@example.org>“ in einem kodierten Wort sähe dort wie die Adresse aus.
	gezeigt := liesNachricht(kopfVon(roh)).Von
	name := strings.TrimSpace(l[0].Name)
	if adresse(gezeigt) != adr || strings.Count(gezeigt, "@") != 1 && !strings.EqualFold(name, adr) || strings.ContainsAny(name, "<>") {
		return ""
	}
	return adr
}

func (st *PGPStand) unterschrieben(l []Schluessel, von string, wer *openpgp.Entity, kennung uint64, err error) {
	st.Schluessel = fmt.Sprintf("%016X", kennung)
	if wer == nil {
		st.Unterschrift = "unbekannt"
		return
	}
	st.Schluessel = fingerabdruck(wer)
	if err != nil {
		st.Unterschrift = "falsch"
		return
	}
	st.Unterschrift = "fremd"
	for _, s := range l {
		if von != "" && s.Fingerabdr == st.Schluessel && slices.Contains(s.Adressen, von) {
			st.Unterschrift, st.Geprueft = "gut", s.Geprueft
		}
	}
}

// oeffnePGP entschlüsselt und prüft eine Mail. Beachtet wird nur, was die
// ganze Mail umfasst: Verschlüsseltes neben fremdem Klartext ist der Trick, mit
// dem sich Inhalte nach außen schmuggeln lassen (EFAIL).
func oeffnePGP(roh []byte, l []Schluessel) ([]byte, *PGPStand) {
	kopf, inhalt := teileKopf(roh)
	art, param := artVon(kopf)
	von := einAbsender(roh)
	var geheim []byte
	alsText := false
	switch {
	case art == "multipart/encrypted" && strings.EqualFold(param["protocol"], "application/pgp-encrypted"):
		if t := rohTeile(inhalt, param["boundary"]); len(t) == 2 {
			geheim = klartextTeil(t[1])
		}
		if geheim == nil {
			return roh, &PGPStand{Verschluesselt: true, Fehler: "Die verschlüsselte Mail ist beschädigt"}
		}
	case art == "text/plain" && bytes.Contains(inhalt[:min(len(inhalt), 4096)], []byte("BEGIN PGP")) || art == "text/plain" && len(inhalt) < 1<<20 && bytes.Contains(inhalt, []byte("LS0tLS1CRUdJTiBQR1Ag")):
		k := bytes.TrimSpace(klartextTeil(roh))
		if !bytes.HasPrefix(k, []byte("-----BEGIN PGP MESSAGE-----")) || !bytes.HasSuffix(k, []byte("-----END PGP MESSAGE-----")) {
			return roh, nil
		}
		geheim, alsText = k, true
	case art == "multipart/signed" && strings.EqualFold(param["protocol"], "application/pgp-signature"):
		st := &PGPStand{}
		return pruefeUnterschrift(kopf, inhalt, param["boundary"], von, l, st, roh), st
	default:
		return roh, nil
	}
	st := &PGPStand{Verschluesselt: true}
	var quelle io.Reader = bytes.NewReader(geheim)
	if a, err := armor.Decode(bytes.NewReader(geheim)); err == nil {
		quelle = a.Body
	}
	m, err := openpgp.ReadMessage(quelle, ring(l), nil, pgpKonfig())
	if err != nil {
		st.Fehler = "Für diese Mail fehlt der passende geheime Schlüssel"
		if !slices.ContainsFunc(l, func(s Schluessel) bool { return s.Eigen }) {
			st.Fehler = "Diese Mail ist verschlüsselt. Unter Einstellungen, Verschlüsselung den eigenen Schlüssel einlesen"
		}
		return roh, st
	}
	if !m.IsEncrypted {
		// Offenes in der Hülle einer verschlüsselten Mail: nicht als geheim ausgeben
		return roh, &PGPStand{Verschluesselt: true, Fehler: "Die Mail gibt sich als verschlüsselt aus, ist es aber nicht"}
	}
	klar, err := io.ReadAll(io.LimitReader(m.UnverifiedBody, maxKlartext+1))
	if err != nil || len(klar) > maxKlartext {
		// Ohne gültige Prüfsumme könnte der Inhalt verändert sein: nichts zeigen
		st.Fehler = "Die verschlüsselte Mail ist beschädigt oder verändert"
		return roh, st
	}
	if m.IsSigned {
		var wer *openpgp.Entity
		if m.SignedBy != nil {
			wer = m.SignedBy.Entity
		}
		sigErr := m.SignatureError
		if sigErr == nil && m.Signature == nil {
			sigErr = errors.New("Unterschrift fehlt")
		}
		st.unterschrieben(l, von, wer, m.SignedByKeyId, sigErr)
	}
	if alsText {
		var b bytes.Buffer
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		b.WriteString(base64.StdEncoding.EncodeToString(klar))
		return setzeEin(kopf, b.Bytes()), st
	}
	fertig := setzeEin(kopf, klar)
	if !m.IsSigned { // manche unterschreiben erst und verschlüsseln dann
		k, i := teileKopf(fertig)
		if art, param := artVon(k); art == "multipart/signed" && strings.EqualFold(param["protocol"], "application/pgp-signature") {
			fertig = pruefeUnterschrift(k, i, param["boundary"], von, l, st, fertig)
		}
	}
	return fertig, st
}

// pruefeUnterschrift gibt nur den unterschriebenen Teil zurück: was daneben
// steht, soll nicht wie unterschrieben aussehen.
func pruefeUnterschrift(kopf []string, inhalt []byte, grenze, von string, l []Schluessel, st *PGPStand, roh []byte) []byte {
	t := rohTeile(inhalt, grenze)
	if len(t) != 2 {
		st.Unterschrift = "falsch"
		return roh
	}
	var sig io.Reader = bytes.NewReader(klartextTeil(t[1]))
	if a, err := armor.Decode(sig); err == nil {
		sig = a.Body
	}
	b, _ := io.ReadAll(io.LimitReader(sig, 1<<20))
	var kennung uint64
	if p, err := packet.Read(bytes.NewReader(b)); err == nil {
		if s, ok := p.(*packet.Signature); ok && s.IssuerKeyId != nil {
			kennung = *s.IssuerKeyId
		}
	}
	// Unterschrieben ist die Fassung mit CRLF
	klar := bytes.ReplaceAll(bytes.ReplaceAll(t[0], []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
	// Wer unterschrieben hat, sagt nur die geprüfte Unterschrift selbst. Die
	// Kennung oben dient der Anzeige: es können mehrere Unterschriften darin stehen.
	wer, err := openpgp.CheckDetachedSignature(ring(l), bytes.NewReader(klar), bytes.NewReader(b), pgpKonfig())
	if err != nil && wer == nil && !errors.Is(err, pgperr.ErrUnknownIssuer) {
		st.Unterschrift, st.Schluessel = "falsch", fmt.Sprintf("%016X", kennung)
		return setzeEin(kopf, t[0])
	}
	st.unterschrieben(l, von, wer, kennung, err)
	return setzeEin(kopf, t[0])
}

// ---------- Schreiben ----------

func grenze() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return "mailr-" + hex.EncodeToString(b)
}

// schuetze unterschreibt eine fertige Mail und verschlüsselt sie auf Wunsch.
func schuetze(roh []byte, l []Schluessel, von string, an []string, verschluesseln bool) ([]byte, error) {
	ich := fuerAdresse(l, von, true)
	if ich == nil {
		return nil, fmt.Errorf("Für %s gibt es keinen eigenen Schlüssel. Er lässt sich unter Einstellungen, Verschlüsselung anlegen", von)
	}
	kopf, inhalt := teileKopf(roh)
	var aussen, innen bytes.Buffer
	for _, f := range kopf {
		if n := feldname(f); strings.HasPrefix(n, "content-") {
			if n == "content-type" && verschluesseln {
				f += ";\r\n protected-headers=\"v1\""
			}
			innen.WriteString(f + "\r\n")
		} else if n == "subject" && verschluesseln {
			// Der Betreff steht nur im verschlüsselten Teil, wie bei Thunderbird
			innen.WriteString(f + "\r\n")
			aussen.WriteString("Subject: ...\r\n")
		} else if n != "mime-version" {
			aussen.WriteString(f + "\r\n")
		}
	}
	innen.WriteString("\r\n")
	innen.Write(inhalt)
	var offen bytes.Buffer
	if err := ich.e.Serialize(&offen); err == nil && offen.Len() < 8000 {
		aussen.WriteString("Autocrypt: addr=" + von + "; prefer-encrypt=mutual; keydata=")
		for s := base64.StdEncoding.EncodeToString(offen.Bytes()); s != ""; {
			n := min(76, len(s))
			aussen.WriteString("\r\n " + s[:n])
			s = s[n:]
		}
		aussen.WriteString("\r\n")
	}
	aussen.WriteString("MIME-Version: 1.0\r\n")
	g := grenze()
	var sig bytes.Buffer
	if !verschluesseln {
		if err := openpgp.ArmoredDetachSign(&sig, ich.e, bytes.NewReader(innen.Bytes()), pgpKonfig()); err != nil {
			return nil, fmt.Errorf("Unterschreiben: %w", err)
		}
		fmt.Fprintf(&aussen, "Content-Type: multipart/signed; micalg=pgp-sha256;\r\n protocol=\"application/pgp-signature\"; boundary=\"%s\"\r\n\r\n--%s\r\n", g, g)
		aussen.Write(innen.Bytes())
		fmt.Fprintf(&aussen, "\r\n--%s\r\nContent-Type: application/pgp-signature; name=\"signature.asc\"\r\n\r\n%s\r\n--%s--\r\n", g, crlf(sig.String()), g)
		return aussen.Bytes(), nil
	}
	nach := []*openpgp.Entity{ich.e} // die Kopie unter Gesendet soll lesbar bleiben
	for _, a := range an {
		s := fuerAdresse(l, a, false)
		if s == nil {
			return nil, fmt.Errorf("Für %s fehlt der Schlüssel, die Mail lässt sich nicht verschlüsseln", a)
		}
		if !slices.Contains(nach, s.e) {
			nach = append(nach, s.e)
		}
	}
	a, err := armor.Encode(&sig, "PGP MESSAGE", nil)
	if err != nil {
		return nil, err
	}
	w, err := openpgp.Encrypt(a, nach, ich.e, nil, pgpKonfig())
	if err != nil {
		return nil, fmt.Errorf("Verschlüsseln: %w", err)
	}
	if _, err = w.Write(innen.Bytes()); err != nil {
		return nil, err
	}
	if err := errors.Join(w.Close(), a.Close()); err != nil {
		return nil, err
	}
	fmt.Fprintf(&aussen, "Content-Type: multipart/encrypted;\r\n protocol=\"application/pgp-encrypted\"; boundary=\"%s\"\r\n\r\n--%s\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n\r\n--%s\r\n"+
		"Content-Type: application/octet-stream; name=\"encrypted.asc\"\r\nContent-Disposition: inline; filename=\"encrypted.asc\"\r\n\r\n%s\r\n--%s--\r\n", g, g, g, crlf(sig.String()), g)
	return aussen.Bytes(), nil
}

func crlf(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}

// ---------- Schlüssel aus Mails ----------

// schluesselIn sucht in einer Mail öffentliche Schlüssel ihres Absenders: als
// Anhang oder in der Kopfzeile Autocrypt.
func schluesselIn(roh []byte, n Nachricht) []*openpgp.Entity {
	var alle openpgp.EntityList
	von := einAbsender(roh)
	if von == "" {
		return nil
	}
	for _, a := range n.Anhaenge {
		if (a.Typ == "application/pgp-keys" || strings.HasSuffix(strings.ToLower(a.Name), ".asc")) && a.Groesse < 1<<20 && len(alle) < 20 {
			if _, b, ok := holeAnhang(roh, a.Nr); ok {
				if l, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(b)); err == nil {
					alle = append(alle, l...)
				}
			}
		}
	}
	kopf, _ := teileKopf(roh)
	for _, f := range kopf {
		if feldname(f) != "autocrypt" || len(f) > 100000 {
			continue
		}
		_, daten, _ := strings.Cut(f, "keydata=")
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(daten), ""))
		if err == nil {
			if l, err := openpgp.ReadKeyRing(bytes.NewReader(b)); err == nil {
				alle = append(alle, l...)
			}
		}
	}
	var aus []*openpgp.Entity
	for _, e := range alle {
		// Der Schlüssel gilt nur für den Absender. Weitere Adressen darin könnte
		// jeder behaupten, etwa die der Bank.
		for name, i := range e.Identities {
			if i.UserId == nil || !strings.EqualFold(i.UserId.Email, von) {
				delete(e.Identities, name)
			}
		}
		if len(e.Identities) == 0 {
			continue
		}
		if s := schluesselAus(e); slices.Contains(s.Adressen, von) && !s.Abgelaufen && e.PrivateKey == nil &&
			!slices.ContainsFunc(aus, func(x *openpgp.Entity) bool { return fingerabdruck(x) == s.Fingerabdr }) {
			aus = append(aus, e)
		}
	}
	return aus
}

// ---------- Schnittstelle ----------

func (a *App) apiPGP(w http.ResponseWriter, _ *http.Request, b string) {
	l, err := a.sp.schluessel(b)
	gib(w, l, err)
}

// apiPGPFuer sagt dem Schreibfenster, ob sich verschlüsseln lässt.
func (a *App) apiPGPFuer(w http.ResponseWriter, r *http.Request, b string) {
	l, err := a.sp.schluessel(b)
	if err != nil {
		fehler(w, err)
		return
	}
	fehlt := []string{}
	an, _ := leseAdressen(r.URL.Query().Get("an"))
	for _, x := range an {
		if fuerAdresse(l, x.Address, false) == nil {
			fehlt = append(fehlt, x.Address)
		}
	}
	gib(w, obj{"eigen": fuerAdresse(l, r.URL.Query().Get("von"), true) != nil, "fehlt": fehlt}, nil)
}

func (a *App) apiPGPNeu(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		Adresse string `json:"adresse"`
	}
	if !rein(w, r, &p) {
		return
	}
	konten, err := a.sp.konten("besitzer=?", b)
	if err != nil {
		fehler(w, err)
		return
	}
	var wer *mail.Address
	for _, k := range konten {
		l, _ := k.absender()
		for _, x := range l {
			if strings.EqualFold(x.Address, p.Adresse) {
				wer = x
			}
		}
	}
	if wer == nil {
		fehler(w, errors.New("Einen Schlüssel gibt es nur für eigene Absenderadressen"))
		return
	}
	l, err := a.sp.schluessel(b)
	if err == nil && fuerAdresse(l, wer.Address, true) != nil {
		err = errors.New("Für diese Adresse gibt es schon einen eigenen Schlüssel")
	}
	if err != nil {
		fehler(w, err)
		return
	}
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune("()<>\x00", r) {
			return -1
		}
		return r
	}, wer.Name)
	e, err := openpgp.NewEntity(name, "", strings.ToLower(wer.Address), pgpKonfig())
	if err == nil {
		err = a.sp.speichereSchluessel(b, e, true)
	}
	gib(w, obj{"ok": true}, err)
}

func (a *App) apiPGPEinlesen(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		Text     string `json:"text"`
		Kennwort string `json:"kennwort"`
	}
	if !rein(w, r, &p) {
		return
	}
	l, err := openpgp.ReadArmoredKeyRing(strings.NewReader(p.Text))
	if err != nil || len(l) == 0 || len(l) > 200 {
		fehler(w, errors.New("Darin steht kein lesbarer OpenPGP-Schlüssel"))
		return
	}
	namen := []string{}
	for _, e := range l {
		if e.PrivateKey != nil {
			// Mit Passwort geschützte Schlüssel einmal öffnen, danach schützt sie Mailr.
			if err := e.DecryptPrivateKeys([]byte(p.Kennwort)); err != nil {
				fehler(w, errors.New("Das Passwort des Schlüssels stimmt nicht"))
				return
			}
			if e.PrivateKey.Encrypted || e.PrivateKey.Dummy() {
				fehler(w, errors.New("Der geheime Teil des Schlüssels fehlt oder lässt sich nicht öffnen"))
				return
			}
		}
		if err := a.sp.speichereSchluessel(b, e, false); err != nil {
			fehler(w, err)
			return
		}
		namen = append(namen, strings.Join(schluesselAus(e).Adressen, ", "))
	}
	gib(w, obj{"namen": namen}, nil)
}

func (a *App) einSchluessel(besitzer string, id uint32) (Schluessel, error) {
	l, err := a.sp.schluessel(besitzer)
	for _, s := range l {
		if s.ID == id {
			return s, nil
		}
	}
	return Schluessel{}, cmp.Or(err, errFehlt)
}

func (a *App) apiPGPOeffentlich(w http.ResponseWriter, r *http.Request, b string) {
	s, err := a.einSchluessel(b, nummer(r, "id"))
	if err != nil {
		fehler(w, err)
		return
	}
	var aus bytes.Buffer
	x, err := armor.Encode(&aus, openpgp.PublicKeyType, nil)
	if err == nil {
		err = errors.Join(s.e.Serialize(x), x.Close())
	}
	if err != nil {
		fehler(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/pgp-keys")
	w.Header().Set("Content-Disposition", `attachment; filename="schluessel-`+s.Fingerabdr[len(s.Fingerabdr)-16:]+`.asc"`)
	_, _ = w.Write(aus.Bytes())
}

// apiPGPGeheim gibt den geheimen Schlüssel zum Sichern heraus, nur mit einem
// neuen Passwort versehen.
func (a *App) apiPGPGeheim(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		Kennwort string `json:"kennwort"`
	}
	if !rein(w, r, &p) {
		return
	}
	s, err := a.einSchluessel(b, nummer(r, "id"))
	switch {
	case err != nil:
	case !s.Eigen || s.ohneGeheim:
		err = errors.New("Zu diesem Schlüssel gibt es hier keinen geheimen Teil")
	case len([]rune(p.Kennwort)) < 12:
		err = errors.New("Das Passwort für die Sicherung braucht mindestens 12 Zeichen")
	}
	var aus bytes.Buffer
	if err == nil {
		err = s.e.EncryptPrivateKeys([]byte(p.Kennwort), pgpKonfig())
	}
	if err == nil {
		x, e := armor.Encode(&aus, openpgp.PrivateKeyType, nil)
		if err = e; err == nil {
			err = errors.Join(s.e.SerializePrivateWithoutSigning(x, nil), x.Close())
		}
	}
	gib(w, obj{"text": aus.String()}, err)
}

func (a *App) apiPGPGeprueft(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		Geprueft bool `json:"geprueft"`
	}
	if rein(w, r, &p) {
		_, err := a.sp.db.Exec("UPDATE pgp SET geprueft=? WHERE id=? AND besitzer=?", p.Geprueft, nummer(r, "id"), b)
		gib(w, obj{"ok": true}, err)
	}
}

func (a *App) apiPGPWeg(w http.ResponseWriter, r *http.Request, b string) {
	_, err := a.sp.db.Exec("DELETE FROM pgp WHERE id=? AND besitzer=?", nummer(r, "id"), b)
	gib(w, obj{"ok": true}, err)
}

// apiMailSchluessel übernimmt den Schlüssel des Absenders aus einer Mail.
func (a *App) apiMailSchluessel(w http.ResponseWriter, r *http.Request, b string) {
	_, roh, n, err := a.lade(b, nummer(r, "id"))
	if err != nil {
		fehler(w, err)
		return
	}
	bund, err := a.sp.schluessel(b)
	if err != nil {
		fehler(w, err)
		return
	}
	// Schon bekannte bleiben, wie sie sind.
	l := slices.DeleteFunc(schluesselIn(roh, n), func(e *openpgp.Entity) bool {
		return slices.ContainsFunc(bund, func(s Schluessel) bool { return s.Fingerabdr == fingerabdruck(e) })
	})
	if len(l) == 0 {
		fehler(w, errors.New("Die Mail enthält keinen neuen Schlüssel des Absenders"))
		return
	}
	for _, e := range l {
		if err := a.sp.speichereSchluessel(b, e, false); err != nil {
			fehler(w, err)
			return
		}
	}
	gib(w, obj{"ok": true}, nil)
}

// neueSchluessel sind die in der Mail, die noch nicht im Bund liegen. anders
// sagt, dass es für die Adresse schon einen anderen gibt.
func neueSchluessel(roh []byte, n Nachricht, l []Schluessel) (neu []Schluessel, anders bool) {
	for _, e := range schluesselIn(roh, n) {
		s := schluesselAus(e)
		if slices.ContainsFunc(l, func(x Schluessel) bool { return x.Fingerabdr == s.Fingerabdr }) {
			continue
		}
		neu = append(neu, s)
		anders = anders || fuerAdresse(l, adresse(n.Von), false) != nil
	}
	return neu, anders
}
