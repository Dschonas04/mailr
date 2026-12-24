package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
	gomail "github.com/emersion/go-message/mail"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	maxText     = 1 << 20 // so viel Text einer Mail kommt in den Index
	maxTeil     = 8 << 20 // so viel eines Text- oder HTML-Teils wird gelesen
	maxTiefe    = 12
	maxBildTeil = 5 << 20
	maxBilder   = 20 << 20 // alle eingesetzten Bilder einer Mail zusammen, jede Wiederholung zählt
)

// Anhang beschreibt einen Teil einer Mail, der kein Text ist.
type Anhang struct {
	Nr      int    `json:"nr"`
	Name    string `json:"name"`
	Typ     string `json:"typ"`
	Groesse int64  `json:"groesse"`
	// Kennung ist gesetzt, wenn das HTML den Teil als Bild einbindet.
	Kennung string `json:"cid,omitempty"`
}

// Nachricht ist eine gelesene Mail.
type Nachricht struct {
	Betreff, Von, An, Cc string
	AntwortAn            string
	Datum                time.Time
	Kennung              string // Message-ID
	Wurzel               string // älteste bekannte Mail des Gesprächs
	Bezuege              []string
	Text, HTML           string
	Abmelden             string // Adresse zum Abbestellen: https: oder mailto:
	Anhaenge             []Anhang
	Kalender             []string  // Inhalt der mitgeschickten ICS-Dateien
	PGP                  *PGPStand // nil: weder verschlüsselt noch unterschrieben
}

// leseTeile geht alle Teile einer Mail durch. Beschädigtes wird so weit
// gelesen, wie es geht: eine kaputte Mail soll trotzdem in der Liste stehen.
func leseTeile(e *message.Entity, tiefe int, f func(e *message.Entity, typ string, param map[string]string)) {
	typ, param, err := e.Header.ContentType()
	if err != nil {
		typ = "text/plain"
	}
	if mr := e.MultipartReader(); mr != nil && tiefe < maxTiefe {
		for {
			t, err := mr.NextPart()
			if t == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
				return
			}
			leseTeile(t, tiefe+1, f)
		}
	}
	f(e, strings.ToLower(typ), param)
}

func oeffne(roh []byte) *message.Entity {
	e, err := message.Read(bytes.NewReader(roh))
	if e == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
		// Kein lesbarer Kopf: alles als Text zeigen
		e, _ = message.New(message.Header{}, bytes.NewReader(roh))
	}
	return e
}

func gueltig(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\ufffd")
}

func dateiname(e *message.Entity, param map[string]string, nr int) string {
	name := ""
	if _, p, err := e.Header.ContentDisposition(); err == nil {
		name = p["filename"]
	}
	if name == "" {
		name = param["name"]
	}
	dec := mime.WordDecoder{CharsetReader: message.CharsetReader}
	if d, err := dec.DecodeHeader(name); err == nil {
		name = d
	}
	name = gueltig(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '"' {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		name = fmt.Sprintf("Anhang-%d", nr)
	}
	return name
}

func istKalender(a Anhang) bool {
	return a.Typ == "text/calendar" || a.Typ == "application/ics" || strings.HasSuffix(strings.ToLower(a.Name), ".ics")
}

func istAnhang(e *message.Entity, typ string) bool {
	art, _, _ := e.Header.ContentDisposition()
	return strings.EqualFold(art, "attachment") || (typ != "text/plain" && typ != "text/html")
}

// liesNachricht zerlegt eine Mail.
func liesNachricht(roh []byte) Nachricht {
	var n Nachricht
	e := oeffne(roh)
	k := gomail.Header{Header: e.Header}
	text := func(name string) string {
		s, err := k.Text(name)
		if err != nil {
			s = k.Get(name)
		}
		return strings.TrimSpace(gueltig(s))
	}
	n.Betreff, n.Von, n.An, n.Cc, n.AntwortAn = text("Subject"), text("From"), text("To"), text("Cc"), text("Reply-To")
	n.Abmelden = abmeldenAus(text("List-Unsubscribe"))
	n.Datum, _ = k.Date()
	n.Kennung, _ = k.MessageID()
	n.Bezuege, _ = k.MsgIDList("References")
	if a, _ := k.MsgIDList("In-Reply-To"); len(n.Bezuege) == 0 {
		n.Bezuege = a
	}
	n.Wurzel = n.Kennung
	if len(n.Bezuege) > 0 {
		n.Wurzel = n.Bezuege[0]
	}
	nr := 0
	leseTeile(e, 0, func(e *message.Entity, typ string, param map[string]string) {
		nr++
		if istAnhang(e, typ) {
			a := Anhang{Nr: nr, Typ: typ, Name: dateiname(e, param, nr), Kennung: strings.Trim(e.Header.Get("Content-Id"), "<> ")}
			if istKalender(a) {
				if a.Name == fmt.Sprintf("Anhang-%d", nr) {
					a.Name = "Termin.ics"
				}
				b, _ := io.ReadAll(io.LimitReader(e.Body, maxICS+1))
				// Google schickt denselben Termin als Teil und als Anhang.
				if s := gueltig(string(b)); len(n.Kalender) < 10 && !slices.Contains(n.Kalender, s) {
					n.Kalender = append(n.Kalender, s)
				}
				a.Groesse = int64(len(b))
			}
			rest, _ := io.Copy(io.Discard, e.Body)
			a.Groesse += rest
			n.Anhaenge = append(n.Anhaenge, a)
			return
		}
		b, _ := io.ReadAll(io.LimitReader(e.Body, maxTeil))
		s := gueltig(string(b))
		if typ == "text/html" {
			n.HTML += s
		} else {
			if n.Text != "" {
				n.Text += "\n"
			}
			n.Text += s
		}
	})
	if strings.TrimSpace(n.Text) == "" && n.HTML != "" {
		n.Text = textAusHTML(n.HTML)
	}
	if len(n.Text) > maxText {
		n.Text = strings.ToValidUTF8(n.Text[:maxText], "")
	}
	return n
}

// holeAnhang liefert den Inhalt des Teils nr.
func holeAnhang(roh []byte, nr int) (a Anhang, inhalt []byte, ok bool) {
	i := 0
	leseTeile(oeffne(roh), 0, func(e *message.Entity, typ string, param map[string]string) {
		if i++; i != nr || !istAnhang(e, typ) {
			return
		}
		inhalt, _ = io.ReadAll(e.Body)
		a, ok = Anhang{Nr: nr, Typ: typ, Name: dateiname(e, param, nr), Groesse: int64(len(inhalt))}, true
	})
	return
}

var absatz = map[atom.Atom]bool{atom.P: true, atom.Div: true, atom.Br: true, atom.Tr: true, atom.Li: true, atom.H1: true,
	atom.H2: true, atom.H3: true, atom.H4: true, atom.Table: true, atom.Blockquote: true, atom.Hr: true}

// textAusHTML ist der lesbare Text, für Suche und Vorschau.
func textAusHTML(s string) string {
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(s))
	still := 0
	for {
		t := z.Next()
		if t == html.ErrorToken {
			break
		}
		switch t {
		case html.TextToken:
			if still == 0 {
				b.WriteString(html.UnescapeString(string(z.Raw())))
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch a := atom.Lookup(name); a {
			case atom.Style, atom.Script, atom.Title:
				if t == html.StartTagToken {
					still++
				} else if t == html.EndTagToken && still > 0 {
					still--
				}
			case atom.Td, atom.Th:
				b.WriteByte(' ')
			default:
				if absatz[a] {
					b.WriteByte('\n')
				}
			}
		}
	}
	return ordneLeerraum(b.String())
}

var unsichtbar = strings.NewReplacer("\u200b", "", "\u200c", "", "\u200d", "", "\ufeff", "", "\u00ad", "", "\u034f", "", "\u2007", " ", "\u00a0", " ", "\r", "")

// ordneLeerraum kürzt Leerraum und entfernt die unsichtbaren Zeichen, mit
// denen Werbemails ihre Vorschau auffüllen.
func ordneLeerraum(s string) string {
	var aus []string
	leer := true
	for z := range strings.SplitSeq(unsichtbar.Replace(s), "\n") {
		z = strings.Join(strings.Fields(z), " ")
		if z == "" && leer {
			continue
		}
		leer = z == ""
		aus = append(aus, z)
	}
	return strings.TrimSpace(strings.Join(aus, "\n"))
}

// abmeldenAus liest die Kopfzeile List-Unsubscribe (RFC 2369). Eine Webseite
// geht vor, sonst eine Mailadresse. Alles andere fällt weg. Mailr ruft die
// Adresse nie selbst auf, das tut erst ein Klick.
func abmeldenAus(kopf string) string {
	post := ""
	for z := range strings.SplitSeq(kopf, ",") {
		z = strings.TrimSpace(z)
		if len(z) < 2 || z[0] != '<' || z[len(z)-1] != '>' {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(z[1 : len(z)-1]))
		switch {
		case err != nil:
		case (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil:
			return u.String()
		case u.Scheme == "mailto" && strings.Contains(u.Opaque, "@") && post == "":
			post = u.String()
		}
	}
	return post
}

var (
	winzig     = regexp.MustCompile(`^\s*[01](\.\d+)?(px)?\s*$`)
	winzigCSS  = regexp.MustCompile(`(?i)(^|;)\s*(max-)?(width|height)\s*:\s*[01](\.\d+)?(px)?\s*(!important\s*)?(;|$)`)
	versteckt  = regexp.MustCompile(`(?i)(^|;)\s*display\s*:\s*none`)
	fernesBild = regexp.MustCompile(`(?i)^\s*(https?:)?//`)
)

// zaehlpixelIn zählt unsichtbare Bilder von fremden Servern. Sie dienen nur
// dazu, dem Absender das Lesen zu melden.
func zaehlpixelIn(s string) int {
	n := 0
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		t := z.Next()
		if t == html.ErrorToken {
			return n
		}
		if t != html.StartTagToken && t != html.SelfClosingTagToken {
			continue
		}
		k := z.Token()
		if k.DataAtom != atom.Img {
			continue
		}
		fern, klein := false, false
		for _, a := range k.Attr {
			switch a.Key {
			case "src":
				fern = fernesBild.MatchString(a.Val)
			case "width", "height":
				klein = klein || winzig.MatchString(a.Val)
			case "style":
				klein = klein || winzigCSS.MatchString(a.Val) || versteckt.MatchString(a.Val)
			}
		}
		if fern && klein {
			n++
		}
	}
}

// ---------- HTML zum Anzeigen ----------

var erlaubt = map[atom.Atom]bool{}

func init() {
	for a := range strings.FieldsSeq("a abbr address article aside b bdi bdo big blockquote body br caption center cite code col colgroup " +
		"dd del details dfn div dl dt em figcaption figure font footer h1 h2 h3 h4 h5 h6 head header hr html i img ins kbd li main mark " +
		"nav ol p pre q s samp section small span strike strong style sub summary sup table tbody td tfoot th thead tr tt u ul var wbr") {
		erlaubt[atom.Lookup([]byte(a))] = true
	}
}

var erlaubteAttribute = map[string]bool{}

func init() {
	for a := range strings.FieldsSeq("align alt bgcolor border cellpadding cellspacing class color cols colspan dir face height hspace " +
		"id lang noshade nowrap rowspan size span start style summary title type valign vspace width background") {
		erlaubteAttribute[a] = true
	}
}

var fremdesCSS = regexp.MustCompile(`(?i)url\(\s*["']?\s*(https?:)?//`)

// saeubereHTML lässt nur Anzeige-Elemente übrig. bild liefert zu einer cid:
// eine data:-Adresse. Gemeldet wird, ob Bilder von fremden Servern vorkommen.
// Die zweite Schranke sind die Kopfzeilen, siehe mailHTML.
func saeubereHTML(s string, bild func(cid string) string) (sauber string, fremd bool) {
	wurzel, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return html.EscapeString(s), false
	}
	var geh func(k *html.Node)
	geh = func(k *html.Node) {
		for c := k.FirstChild; c != nil; {
			naechster := c.NextSibling
			switch c.Type {
			case html.CommentNode, html.RawNode:
				k.RemoveChild(c)
			case html.ElementNode:
				if c.Namespace != "" || !erlaubt[c.DataAtom] {
					// Unbekanntes verschwindet, sein Inhalt bleibt. Gefährliches geht ganz.
					switch c.DataAtom {
					case atom.Form, atom.Button, atom.Label, atom.Fieldset, atom.Picture, atom.Noscript:
						erstes := c.FirstChild
						for i := c.FirstChild; i != nil; {
							n := i.NextSibling
							c.RemoveChild(i)
							k.InsertBefore(i, c)
							i = n
						}
						if erstes != nil {
							naechster = erstes
						}
					}
					k.RemoveChild(c)
					break
				}
				var attr []html.Attribute
				for _, a := range c.Attr {
					name := strings.ToLower(a.Key)
					switch {
					case name == "href" && c.DataAtom == atom.A:
						u, err := url.Parse(strings.TrimSpace(a.Val))
						if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "mailto") {
							continue
						}
						attr = append(attr, html.Attribute{Key: "href", Val: u.String()},
							html.Attribute{Key: "target", Val: "_blank"}, html.Attribute{Key: "rel", Val: "noopener noreferrer"})
					case name == "src" && c.DataAtom == atom.Img:
						v := strings.TrimSpace(a.Val)
						klein := strings.ToLower(v)
						switch {
						case strings.HasPrefix(klein, "cid:"):
							v = bild(v[4:])
						case strings.HasPrefix(klein, "http:"), strings.HasPrefix(klein, "https:"), strings.HasPrefix(v, "//"):
							fremd = true
						case !strings.HasPrefix(klein, "data:image/"):
							v = ""
						}
						if v != "" {
							attr = append(attr, html.Attribute{Key: "src", Val: v})
						}
					case erlaubteAttribute[name] && a.Namespace == "":
						if name == "style" && fremdesCSS.MatchString(a.Val) || name == "background" {
							fremd = true
						}
						attr = append(attr, html.Attribute{Key: name, Val: a.Val})
					}
				}
				c.Attr = attr
				if c.DataAtom == atom.Style && c.FirstChild != nil && fremdesCSS.MatchString(c.FirstChild.Data) {
					fremd = true
				}
				geh(c)
			}
			c = naechster
		}
	}
	geh(wurzel)
	var b strings.Builder
	_ = html.Render(&b, wurzel)
	return b.String(), fremd
}

// htmlMitBildern bereitet das HTML einer Mail auf und setzt die mitgeschickten
// Bilder ein.
func htmlMitBildern(roh []byte, n Nachricht) (string, bool) {
	fertig, rest := map[string]string{}, maxBilder
	return saeubereHTML(n.HTML, func(cid string) string {
		if c, err := url.PathUnescape(cid); err == nil {
			cid = c
		}
		d, bekannt := fertig[cid]
		if !bekannt {
			for _, a := range n.Anhaenge {
				if a.Kennung == cid && strings.HasPrefix(a.Typ, "image/") && a.Groesse <= maxBildTeil {
					if _, b, ok := holeAnhang(roh, a.Nr); ok {
						d = "data:" + a.Typ + ";base64," + base64.StdEncoding.EncodeToString(b)
						break
					}
				}
			}
			fertig[cid] = d
		}
		if len(d) > rest {
			return ""
		}
		rest -= len(d)
		return d
	})
}

// anzeigename ist der Name aus „Name <adresse>“, sonst die Adresse.
func anzeigename(s string) string {
	if a, err := mail.ParseAddress(s); err == nil {
		if a.Name != "" {
			return a.Name
		}
		return a.Address
	}
	if i := strings.IndexByte(s, '<'); i > 0 {
		return strings.Trim(s[:i], ` "`)
	}
	return s
}

func adresse(s string) string {
	if a, err := mail.ParseAddress(s); err == nil {
		return strings.ToLower(a.Address)
	}
	if i, j := strings.LastIndexByte(s, '<'), strings.LastIndexByte(s, '>'); i >= 0 && j > i {
		return strings.ToLower(s[i+1 : j])
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func kuerze(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
