package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"mailr/suche"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

const (
	abfrageAlle = 5 * time.Minute
	stapel      = 200 // Mails je Abruf
)

// Verteiler meldet offenen Fenstern, dass sich etwas geändert hat.
type Verteiler struct {
	mu    sync.Mutex
	hoert map[chan struct{}]string
}

func (v *Verteiler) an(besitzer string) (chan struct{}, func()) {
	c := make(chan struct{}, 1)
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.hoert == nil {
		v.hoert = map[chan struct{}]string{}
	}
	v.hoert[c] = besitzer
	return c, func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		delete(v.hoert, c)
	}
}

func (v *Verteiler) melde(besitzer string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for c, b := range v.hoert {
		if b == besitzer {
			stupse(c)
		}
	}
}

func stupse(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Abgleich hält je Konto eine Verbindung zum Holen offen und eine zweite für
// das, was in der Oberfläche passiert.
type Abgleich struct {
	sp  *Speicher
	ver *Verteiler
	ctx context.Context
	// nachNeu läuft für neu eingegangene Mails, dort hängen die Regeln.
	nachNeu func(besitzer string, ids []uint32)

	mu       sync.Mutex
	postfach map[uint32]*Postfach
	wartet   sync.WaitGroup
	pause    time.Duration // erste Pause nach einem Fehler
}

type Postfach struct {
	konto   Konto
	abbruch context.CancelFunc
	fertig  chan struct{}
	anstoss chan struct{}

	mu    sync.Mutex
	stand Zustand

	// vergleich hält Verschieben und Löschen an, solange ein Ordner mit dem
	// Server verglichen wird. Sonst sähe der Abgleich eine gerade verschobene
	// Mail als gelöscht an.
	vergleich sync.Mutex

	aktionMu sync.Mutex
	aktion   *imapclient.Client
}

// Zustand eines Kontos für die Oberfläche.
type Zustand struct {
	Text   string `json:"text"`
	Fehler string `json:"fehler,omitempty"`
	Laeuft bool   `json:"laeuft"`
}

func neuerAbgleich(ctx context.Context, sp *Speicher, ver *Verteiler) *Abgleich {
	return &Abgleich{sp: sp, ver: ver, ctx: ctx, postfach: map[uint32]*Postfach{}, pause: 10 * time.Second}
}

func (p *Postfach) setze(a *Abgleich, z Zustand) {
	p.mu.Lock()
	gleich := p.stand == z
	p.stand = z
	p.mu.Unlock()
	if !gleich {
		a.ver.melde(p.konto.Besitzer)
	}
}

// Starte beginnt den Abgleich eines Kontos, ein laufender wird ersetzt.
func (a *Abgleich) Starte(k Konto) {
	a.Stoppe(k.ID)
	ctx, ab := context.WithCancel(a.ctx)
	p := &Postfach{konto: k, abbruch: ab, anstoss: make(chan struct{}, 1), fertig: make(chan struct{})}
	a.mu.Lock()
	a.postfach[k.ID] = p
	a.mu.Unlock()
	a.wartet.Go(func() {
		defer close(p.fertig)
		a.halte(ctx, p)
	})
}

func (a *Abgleich) Stoppe(konto uint32) {
	a.mu.Lock()
	p := a.postfach[konto]
	delete(a.postfach, konto)
	a.mu.Unlock()
	if p == nil {
		return
	}
	p.abbruch()
	<-p.fertig
	p.aktionMu.Lock()
	defer p.aktionMu.Unlock()
	if p.aktion != nil {
		p.aktion.Close()
		p.aktion = nil
	}
}

func (a *Abgleich) hole(konto uint32) *Postfach {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.postfach[konto]
}

func (a *Abgleich) Zustand(konto uint32) Zustand {
	if p := a.hole(konto); p != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.stand
	}
	return Zustand{Text: "angehalten"}
}

// Anstossen holt sofort statt erst bei der nächsten Abfrage.
func (a *Abgleich) Anstossen(konto uint32) {
	if p := a.hole(konto); p != nil {
		stupse(p.anstoss)
	}
}

// ---------- Verbindung ----------

var (
	errAnmeldung  = errors.New("Anmeldung abgelehnt")
	errAngehalten = errors.New("Das Konto ist angehalten")
)

// nurEntfernte verbietet Mailservern auf diesem Rechner. Gesetzt, sobald sich
// Leute aus der Ferne anmelden; im Programm auf dem Schreibtisch nicht.
var nurEntfernte atomic.Bool

func gesperrteIP(ip net.IP) bool {
	return ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast()
}

// waehler prüft die Adresse erst beim Verbinden: ein Name könnte beim Anlegen
// des Kontos auf eine andere Adresse gezeigt haben als später.
func waehler() *net.Dialer {
	return &net.Dialer{Timeout: 15 * time.Second, KeepAlive: time.Minute, Control: func(_, ziel string, _ syscall.RawConn) error {
		if !nurEntfernte.Load() {
			return nil
		}
		host, _, err := net.SplitHostPort(ziel)
		if err != nil {
			return err
		}
		host, _, _ = strings.Cut(host, "%")
		if gesperrteIP(net.ParseIP(host)) {
			return errors.New("diese Adresse ist gesperrt")
		}
		return nil
	}}
}

func verbinde(ctx context.Context, k Konto, h *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	ziel := net.JoinHostPort(k.IMAPHost, strconv.Itoa(k.IMAPPort))
	o := &imapclient.Options{UnilateralDataHandler: h, Dialer: waehler(),
		TLSConfig: &tls.Config{ServerName: k.IMAPHost, MinVersion: tls.VersionTLS12}}
	var c *imapclient.Client
	var err error
	switch k.IMAPTLS {
	case "ohne":
		c, err = imapclient.DialInsecure(ziel, o)
	case "starttls":
		c, err = imapclient.DialStartTLS(ziel, o)
	default:
		c, err = imapclient.DialTLS(ziel, o)
	}
	if err != nil {
		return nil, fmt.Errorf("%s nicht erreichbar: %w", ziel, err)
	}
	halt := context.AfterFunc(ctx, func() { c.Close() })
	defer halt()
	if err := c.Login(k.Nutzer, k.Kennwort).Wait(); err != nil {
		c.Close()
		var antwort *imap.Error
		if errors.As(err, &antwort) {
			return nil, fmt.Errorf("%w: %s", errAnmeldung, antwort.Text)
		}
		return nil, err
	}
	return c, nil
}

// halte sorgt dafür, dass die Verbindung steht, bis das Konto angehalten wird.
func (a *Abgleich) halte(ctx context.Context, p *Postfach) {
	pause := a.pause
	for ctx.Err() == nil {
		p.setze(a, Zustand{Text: "verbindet", Laeuft: true})
		beginn := time.Now()
		err := a.sitzung(ctx, p)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("Konto %d: %v", p.konto.ID, err)
		}
		if time.Since(beginn) > 10*time.Minute {
			pause = a.pause
		}
		if errors.Is(err, errAnmeldung) {
			// Nicht im Sekundentakt falsch anmelden, sonst sperrt der Anbieter.
			pause = max(pause, 15*time.Minute)
		}
		if err != nil {
			p.setze(a, Zustand{Text: "getrennt", Fehler: err.Error()})
		}
		select {
		case <-ctx.Done():
			return
		case <-p.anstoss:
		case <-time.After(pause):
		}
		pause = min(pause*2, 15*time.Minute)
	}
}

// sitzung gleicht ab und wartet dann per IDLE auf Neues, bis etwas scheitert.
func (a *Abgleich) sitzung(ctx context.Context, p *Postfach) error {
	neues := make(chan struct{}, 1)
	c, err := verbinde(ctx, p.konto, &imapclient.UnilateralDataHandler{
		Expunge: func(uint32) { stupse(neues) },
		Mailbox: func(*imapclient.UnilateralDataMailbox) { stupse(neues) },
		Fetch: func(m *imapclient.FetchMessageData) {
			_, _ = m.Collect()
			stupse(neues)
		},
	})
	if err != nil {
		return err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	alles := true
	for {
		liste, err := a.ordnerliste(c, p.konto)
		if err != nil {
			return err
		}
		var eingang *Ordner
		for i := range liste {
			if liste[i].Rolle == Eingang {
				eingang = &liste[i]
			}
		}
		if alles {
			for _, o := range liste {
				if err := a.gleicheAb(ctx, c, p, o); err != nil {
					return fmt.Errorf("Ordner %s: %w", o.Name, err)
				}
			}
			alles = false
		}
		// Der Eingang zuletzt noch einmal: er bleibt für IDLE geöffnet.
		if eingang != nil {
			select {
			case <-neues:
			default:
			}
			o, err := a.sp.einOrdner(p.konto.Besitzer, eingang.ID)
			if err != nil {
				return err
			}
			if err := a.gleicheAb(ctx, c, p, o); err != nil {
				return fmt.Errorf("Ordner %s: %w", o.Name, err)
			}
		}
		p.setze(a, Zustand{Text: "aktuell"})
		if !c.Caps().Has(imap.CapIdle) || eingang == nil {
			select {
			case <-ctx.Done():
				return nil
			case <-p.anstoss:
			case <-time.After(abfrageAlle):
			}
			alles = true
			continue
		}
		if alles, err = a.warte(ctx, c, p, neues); err != nil || ctx.Err() != nil {
			return err
		}
	}
}

const nachfrage = 3 * time.Second

// warte liegt per IDLE auf der Lauer, bis es etwas zu holen gibt. alles sagt,
// ob dann alle Ordner dran sind oder nur der Eingang.
//
// Was zwischen dem Abgleich und dem Beginn von IDLE eintrifft, muss ein Server
// nicht von selbst melden, wohl aber nach dem nächsten Befehl. Deshalb ein
// NOOP davor und das erste IDLE nur kurz.
func (a *Abgleich) warte(ctx context.Context, c *imapclient.Client, p *Postfach, neues chan struct{}) (alles bool, err error) {
	if err := c.Noop().Wait(); err != nil {
		return false, err
	}
	for _, dauer := range []time.Duration{nachfrage, abfrageAlle} {
		select {
		case <-neues:
			return false, nil
		default:
		}
		idle, err := c.Idle()
		if err != nil {
			return false, err
		}
		da := false
		uhr := time.NewTimer(dauer)
		select {
		case <-ctx.Done():
			uhr.Stop()
			return false, nil
		case <-c.Closed():
			uhr.Stop()
			return false, errors.New("Verbindung beendet")
		case <-neues:
			da = true
		case <-p.anstoss:
			da, alles = true, true
		case <-uhr.C:
		}
		uhr.Stop()
		if err := idle.Close(); err != nil {
			return false, err
		}
		if err := idle.Wait(); err != nil {
			return false, err
		}
		if da {
			return alles, nil
		}
	}
	return true, nil
}

var rollenAttr = map[imap.MailboxAttr]string{imap.MailboxAttrSent: Gesendet, imap.MailboxAttrDrafts: Entwuerfe,
	imap.MailboxAttrTrash: Papierkorb, imap.MailboxAttrJunk: Spam, imap.MailboxAttrArchive: Archiv, imap.MailboxAttrAll: Alle}

var rollenNamen = map[string]string{"sent": Gesendet, "sent items": Gesendet, "sent messages": Gesendet, "gesendet": Gesendet, "gesendete objekte": Gesendet,
	"gesendete elemente": Gesendet, "drafts": Entwuerfe, "entwürfe": Entwuerfe, "trash": Papierkorb, "papierkorb": Papierkorb, "gelöscht": Papierkorb,
	"deleted items": Papierkorb, "gelöschte elemente": Papierkorb, "gelöschte objekte": Papierkorb, "deleted messages": Papierkorb,
	"spam": Spam, "junk": Spam, "junk-e-mail": Spam, "spamverdacht": Spam, "archive": Archiv, "archiv": Archiv}

// ordnerliste holt die Ordner vom Server und gleicht die Tabelle ab.
func (a *Abgleich) ordnerliste(c *imapclient.Client, k Konto) ([]Ordner, error) {
	daten, err := c.List("", "*", nil).Collect()
	if err != nil {
		return nil, err
	}
	vergeben := map[string]bool{}
	rolle := map[string]string{}
	for _, d := range daten { // erst was der Server sagt, dann nach Namen
		if strings.EqualFold(d.Mailbox, "INBOX") {
			rolle[d.Mailbox], vergeben[Eingang] = Eingang, true
		}
		for _, at := range d.Attrs {
			if r := rollenAttr[at]; r != "" && !vergeben[r] {
				rolle[d.Mailbox], vergeben[r] = r, true
			}
		}
	}
	var namen []string
	for _, d := range daten {
		if slices.Contains(d.Attrs, imap.MailboxAttrNoSelect) || slices.Contains(d.Attrs, imap.MailboxAttrNonExistent) {
			continue
		}
		kurz := d.Mailbox
		if d.Delim != 0 {
			kurz = kurz[strings.LastIndex(kurz, string(d.Delim))+1:]
		}
		if r := rollenNamen[strings.ToLower(kurz)]; r != "" && !vergeben[r] && rolle[d.Mailbox] == "" {
			rolle[d.Mailbox], vergeben[r] = r, true
		}
		namen = append(namen, d.Mailbox)
		if _, err := a.sp.db.Exec(`INSERT INTO ordner (konto, name, trenner, rolle) VALUES (?,?,?,?)
			ON CONFLICT (konto, name) DO UPDATE SET trenner=excluded.trenner, rolle=excluded.rolle WHERE trenner<>excluded.trenner OR rolle<>excluded.rolle`,
			k.ID, d.Mailbox, string(d.Delim), rolle[d.Mailbox]); err != nil {
			return nil, err
		}
	}
	alle, err := a.sp.ordner("o.konto=?", k.ID)
	if err != nil {
		return nil, err
	}
	da := alle[:0]
	for _, o := range alle {
		if slices.Contains(namen, o.Name) {
			da = append(da, o)
			continue
		}
		ids, err := a.sp.ids("SELECT id FROM mails WHERE ordner=?", o.ID)
		if err != nil {
			return nil, err
		}
		if err := a.sp.loesche(ids); err != nil {
			return nil, err
		}
		if _, err := a.sp.db.Exec("DELETE FROM ordner WHERE id=?", o.ID); err != nil {
			return nil, err
		}
	}
	return da, nil
}

func ausFlags(f []imap.Flag) (m suche.Marke) {
	for _, x := range f {
		switch imap.Flag(strings.ToLower(string(x))) {
		case `\seen`:
			m |= suche.Gelesen
		case `\flagged`:
			m |= suche.Markiert
		case `\answered`:
			m |= suche.Beantwortet
		case `\draft`:
			m |= suche.Entwurf
		}
	}
	return
}

const vomServer = suche.Gelesen | suche.Markiert | suche.Beantwortet | suche.Entwurf

type oertlich struct {
	id     uint32
	marken suche.Marke
}

func (a *Abgleich) oertliche(ordner uint32) (map[uint32]oertlich, error) {
	z, err := a.sp.db.Query("SELECT uid, id, marken FROM mails WHERE ordner=?", ordner)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	da := map[uint32]oertlich{}
	for z.Next() {
		var uid uint32
		var o oertlich
		if err := z.Scan(&uid, &o.id, &o.marken); err != nil {
			return nil, err
		}
		da[uid] = o
	}
	return da, z.Err()
}

// gleicheAb bringt einen Ordner auf den Stand des Servers.
func (a *Abgleich) gleicheAb(ctx context.Context, c *imapclient.Client, p *Postfach, o Ordner) error {
	p.vergleich.Lock()
	offen := true
	frei := func() {
		if offen {
			offen = false
			p.vergleich.Unlock()
		}
	}
	defer frei()
	da, err := a.oertliche(o.ID)
	if err != nil {
		return err
	}
	cond := c.Caps().Has(imap.CapCondStore)
	s, err := c.Select(o.Name, &imap.SelectOptions{ReadOnly: true, CondStore: cond}).Wait()
	if err != nil {
		var nein *imap.Error
		if errors.As(err, &nein) {
			log.Printf("Konto %d: Ordner %s lässt sich nicht öffnen: %v", o.Konto, o.Name, err)
			return nil
		}
		return err
	}
	if o.uidvalidity != 0 && s.UIDValidity != o.uidvalidity {
		// Der Server hat neu nummeriert, die alten Zuordnungen gelten nicht mehr.
		var ids []uint32
		for _, l := range da {
			ids = append(ids, l.id)
		}
		if err := a.sp.loesche(ids); err != nil {
			return err
		}
		clear(da)
		o.uidnext, o.modseq = 0, 0
	}
	erster := o.uidnext == 0
	if !erster && cond && s.HighestModSeq != 0 && s.HighestModSeq == o.modseq && uint32(s.UIDNext) == o.uidnext && int(s.NumMessages) == len(da) {
		return nil
	}
	var neu []imap.UID
	geaendert := false
	if s.NumMessages > 0 {
		alle := imap.UIDSet{}
		alle.AddRange(1, 0)
		abruf := c.Fetch(alle, &imap.FetchOptions{UID: true, Flags: true})
		for m := abruf.Next(); m != nil; m = abruf.Next() {
			d, err := m.Collect()
			if err != nil {
				abruf.Close()
				return err
			}
			l, bekannt := da[uint32(d.UID)]
			if !bekannt {
				neu = append(neu, d.UID)
				continue
			}
			delete(da, uint32(d.UID))
			if soll := ausFlags(d.Flags); soll != l.marken&vomServer {
				if err := a.sp.setzeMarken([]uint32{l.id}, soll, vomServer&^soll); err != nil {
					abruf.Close()
					return err
				}
				geaendert = true
			}
		}
		if err := abruf.Close(); err != nil {
			return err
		}
	}
	// Was jetzt noch in da steht, gibt es auf dem Server nicht mehr.
	var ids []uint32
	for _, l := range da {
		ids = append(ids, l.id)
	}
	if err := a.sp.loesche(ids); err != nil {
		return err
	}
	geaendert = geaendert || len(ids) > 0
	frei() // Holen kann lange dauern, dabei darf schon sortiert werden

	slices.SortFunc(neu, func(x, y imap.UID) int { return int(int64(y) - int64(x)) }) // Neueste zuerst
	var dazu []uint32
	for i := 0; i < len(neu); i += stapel {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(neu) > stapel {
			p.setze(a, Zustand{Text: fmt.Sprintf("%s: %d von %d", o.Name, i, len(neu)), Laeuft: true})
		}
		ids, err := a.lade(c, o, neu[i:min(i+stapel, len(neu))])
		if err != nil {
			return err
		}
		dazu = append(dazu, ids...)
		a.ver.melde(p.konto.Besitzer)
	}
	if _, err := a.sp.db.Exec("UPDATE ordner SET uidvalidity=?, uidnext=?, modseq=? WHERE id=?",
		s.UIDValidity, max(1, uint32(s.UIDNext)), int64(s.HighestModSeq), o.ID); err != nil {
		return err
	}
	if o.Rolle == Eingang && !erster && len(dazu) > 0 && a.nachNeu != nil {
		a.nachNeu(p.konto.Besitzer, dazu)
	}
	if geaendert || len(dazu) > 0 {
		a.ver.melde(p.konto.Besitzer)
	}
	return nil
}

func (a *Abgleich) lade(c *imapclient.Client, o Ordner, uids []imap.UID) ([]uint32, error) {
	ganz := &imap.FetchItemBodySection{Peek: true}
	abruf := c.Fetch(imap.UIDSetNum(uids...), &imap.FetchOptions{UID: true, Flags: true, InternalDate: true, BodySection: []*imap.FetchItemBodySection{ganz}})
	var dazu []uint32
	for m := abruf.Next(); m != nil; m = abruf.Next() {
		d, err := m.Collect() // immer nur eine Mail im Speicher
		if err == nil {
			if roh := d.FindBodySection(ganz); roh != nil {
				var id uint32
				if id, err = a.sp.neueMail(o, uint32(d.UID), ausFlags(d.Flags), d.InternalDate, roh); id != 0 {
					dazu = append(dazu, id)
				}
			}
		}
		if err != nil {
			abruf.Close()
			return dazu, err
		}
	}
	return dazu, abruf.Close()
}

// ---------- Aktionen ----------

// fuehreAus erledigt etwas auf der zweiten Verbindung. Ist sie inzwischen
// abgelaufen, wird einmal neu verbunden.
func (a *Abgleich) fuehreAus(konto uint32, f func(c *imapclient.Client) error) error {
	p := a.hole(konto)
	if p == nil {
		return errAngehalten
	}
	p.aktionMu.Lock()
	defer p.aktionMu.Unlock()
	if p.aktion != nil {
		select {
		case <-p.aktion.Closed():
			p.aktion = nil
		default:
			if p.aktion.Noop().Wait() != nil {
				p.aktion.Close()
				p.aktion = nil
			}
		}
	}
	if p.aktion == nil {
		c, err := verbinde(a.ctx, p.konto, nil)
		if err != nil {
			return err
		}
		p.aktion = c
	}
	return f(p.aktion)
}

func waehle(c *imapclient.Client, o Ordner) error {
	s, err := c.Select(o.Name, nil).Wait()
	if err != nil {
		return err
	}
	if s.UIDValidity != o.uidvalidity {
		return errors.New("Der Server hat den Ordner neu nummeriert, bitte gleich noch einmal versuchen")
	}
	return nil
}

// jeOrdner gruppiert Mails nach Ordner und ruft f mit geöffnetem Ordner auf.
func (a *Abgleich) jeOrdner(besitzer string, ids []uint32, f func(c *imapclient.Client, o Ordner, m []Mail, uids imap.UIDSet) error) error {
	alle, err := a.sp.mails(besitzer, ids)
	if err != nil {
		return err
	}
	if len(alle) == 0 {
		return errFehlt
	}
	nach := map[uint32][]Mail{}
	for _, m := range alle {
		nach[m.Ordner] = append(nach[m.Ordner], m)
	}
	for id, m := range nach {
		o, err := a.sp.einOrdner(besitzer, id)
		if err != nil {
			return err
		}
		var uids imap.UIDSet
		for _, x := range m {
			uids.AddNum(imap.UID(x.uid))
		}
		p := a.hole(o.Konto)
		if p == nil {
			return errAngehalten
		}
		p.vergleich.Lock()
		err = a.fuehreAus(o.Konto, func(c *imapclient.Client) error {
			if err := waehle(c, o); err != nil {
				return err
			}
			return f(c, o, m, uids)
		})
		p.vergleich.Unlock()
		if err != nil {
			return err
		}
	}
	a.ver.melde(besitzer)
	return nil
}

func nummern(m []Mail) []uint32 {
	ids := make([]uint32, len(m))
	for i := range m {
		ids[i] = m[i].ID
	}
	return ids
}

var flags = map[suche.Marke]imap.Flag{suche.Gelesen: imap.FlagSeen, suche.Markiert: imap.FlagFlagged, suche.Beantwortet: imap.FlagAnswered}

// Markiere schaltet eine Marke auf dem Server und hier.
func (a *Abgleich) Markiere(besitzer string, ids []uint32, marke suche.Marke, an bool) error {
	return a.jeOrdner(besitzer, ids, func(c *imapclient.Client, _ Ordner, m []Mail, uids imap.UIDSet) error {
		op := imap.StoreFlagsAdd
		if !an {
			op = imap.StoreFlagsDel
		}
		if err := c.Store(uids, &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{flags[marke]}}, nil).Close(); err != nil {
			return err
		}
		if an {
			return a.sp.setzeMarken(nummern(m), marke, 0)
		}
		return a.sp.setzeMarken(nummern(m), 0, marke)
	})
}

// Verschiebe legt Mails in einen anderen Ordner desselben Kontos.
func (a *Abgleich) Verschiebe(besitzer string, ids []uint32, ziel Ordner) error {
	alle, err := a.sp.mails(besitzer, ids)
	if err != nil {
		return err
	}
	for _, m := range alle {
		if m.Konto != ziel.Konto {
			return errors.New("Verschieben geht nur innerhalb eines Kontos")
		}
	}
	return a.jeOrdner(besitzer, ids, func(c *imapclient.Client, o Ordner, m []Mail, uids imap.UIDSet) error {
		if o.ID == ziel.ID {
			return nil
		}
		d, err := c.Move(uids, ziel.Name).Wait()
		if err != nil {
			return err
		}
		quelle, _ := d.SourceUIDs.(imap.UIDSet)
		dort, _ := d.DestUIDs.(imap.UIDSet)
		alt, ok1 := quelle.Nums()
		neu, ok2 := dort.Nums()
		neueUID := map[uint32]uint32{}
		if ok1 && ok2 && len(alt) == len(neu) {
			for i := range alt {
				neueUID[uint32(alt[i])] = uint32(neu[i])
			}
		}
		for _, x := range m {
			// Nennt der Server die neue Nummer nicht, holt der Abgleich die Mail neu.
			if uid := neueUID[x.uid]; uid != 0 {
				err = a.sp.verschoben(x.ID, ziel.ID, uid)
			} else {
				err = a.sp.loesche([]uint32{x.ID})
				a.Anstossen(o.Konto)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// Loesche entfernt endgültig, und nur aus Papierkorb und Spam.
func (a *Abgleich) Loesche(besitzer string, ids []uint32) error {
	return a.jeOrdner(besitzer, ids, func(c *imapclient.Client, o Ordner, m []Mail, uids imap.UIDSet) error {
		if o.Rolle != Papierkorb && o.Rolle != Spam {
			return errors.New("Endgültig löschen geht nur im Papierkorb und im Spam")
		}
		if !c.Caps().Has(imap.CapUIDPlus) && !c.Caps().Has(imap.CapIMAP4rev2) {
			return errors.New("Der Server kann einzelne Mails nicht endgültig löschen")
		}
		if err := c.Store(uids, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		if err := c.UIDExpunge(uids).Close(); err != nil {
			return err
		}
		return a.sp.loesche(nummern(m))
	})
}

// LegeAb kopiert eine gesendete Mail in einen Ordner.
func (a *Abgleich) LegeAb(o Ordner, roh []byte) error {
	err := a.fuehreAus(o.Konto, func(c *imapclient.Client) error {
		w := c.Append(o.Name, int64(len(roh)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}, Time: time.Now()})
		if _, err := w.Write(roh); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		_, err := w.Wait()
		return err
	})
	a.Anstossen(o.Konto)
	return err
}
