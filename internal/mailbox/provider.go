package mailbox

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

var dnsLabel = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")
var localPart = regexp.MustCompile("^[A-Za-z0-9._%+-]{1,64}$")

func domainName(name string) bool {
	if len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	for _, part := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(part) {
			return false
		}
	}
	return true
}
func validMailbox(v string) bool {
	local, domain, ok := strings.Cut(v, "@")
	return ok && len(v) <= 254 && localPart.MatchString(local) && local[0] != '.' && !strings.HasSuffix(local, ".") && !strings.Contains(local, "..") && domainName(domain)
}
func validPin(endpoint, name string) bool {
	hp, err := netip.ParseAddrPort(endpoint)
	if err != nil || hp.Port() == 0 || hp.Addr().Zone() != "" || hp.Addr().Is4In6() || !(hp.Addr().IsGlobalUnicast() || hp.Addr().IsLoopback()) {
		return false
	}
	if ip, err := netip.ParseAddr(name); err == nil {
		return ip == hp.Addr()
	}
	return domainName(name)
}
func printable(v string, limit int) bool {
	if len(v) > limit || strings.TrimSpace(v) == "" {
		return false
	}
	for _, ch := range v {
		if ch < 32 || ch > 126 {
			return false
		}
	}
	return true
}

// ValidateProvider requires literal operator-provisioned endpoints and explicit
// TLS verification names. No DNS lookup or opportunistic STARTTLS is used.
func ValidateProvider(c Config) error {
	if !c.Provider || c.Roots == nil || c.Baseline.IsZero() || !validMailbox(c.Address) || !printable(c.User, 128) || !printable(c.Password, 256) || !validPin(c.IMAP, c.IMAPServerName) {
		return Invalid
	}
	if c.SMTP != "" || c.SMTPServerName != "" {
		if !validPin(c.SMTP, c.SMTPServerName) {
			return Invalid
		}
	}
	return nil
}
func imapQuote(s string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(s) + "\""
}

func criticalHeader(name string) bool {
	switch strings.ToLower(name) {
	case "from", "reply-to", "sender", "message-id", "in-reply-to", "references", "subject", "content-type", "content-disposition", "content-transfer-encoding":
		return true
	}
	return false
}

// A deliberately bounded plain-text MIME profile. An address is a reply
// destination, never proof of identity. No envelope extension is assumed.
func parseProvider(h mail.Header, body []byte) (Message, error) {
	sender, err := mail.ParseAddress(h.Get("From"))
	if err != nil || !validMailbox(sender.Address) {
		return Message{}, Invalid
	}
	if reply := h.Get("Reply-To"); reply != "" {
		v, e := mail.ParseAddress(reply)
		if e != nil || v.Address != sender.Address {
			return Message{}, Invalid
		}
	}
	if typ := h.Get("Content-Type"); typ != "" {
		media, params, e := mime.ParseMediaType(typ)
		charset := strings.ToLower(params["charset"])
		if e != nil || media != "text/plain" || params["name"] != "" || charset != "" && charset != "utf-8" && charset != "us-ascii" {
			return Message{}, Invalid
		}
	}
	if disp := h.Get("Content-Disposition"); disp != "" && !strings.EqualFold(disp, "inline") {
		return Message{}, Invalid
	}
	var src io.Reader = bytes.NewReader(body)
	switch strings.ToLower(h.Get("Content-Transfer-Encoding")) {
	case "", "7bit", "8bit":
	case "quoted-printable":
		src = quotedprintable.NewReader(src)
	case "base64":
		src = base64.NewDecoder(base64.StdEncoding, src)
	default:
		return Message{}, Invalid
	}
	decoded, e := io.ReadAll(io.LimitReader(src, (1<<20)+1))
	if e != nil || !safe(string(decoded), 1<<20) {
		return Message{}, Invalid
	}
	subject, e := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if e != nil || !safe(subject, 250) || strings.ContainsAny(subject, "\r\n") {
		return Message{}, Invalid
	}
	m := Message{ID: h.Get("Message-ID"), From: sender.Address, Subject: subject, Text: string(decoded), Parent: h.Get("In-Reply-To")}
	if m.Parent == "" {
		if refs := strings.Fields(h.Get("References")); len(refs) > 0 {
			m.Parent = refs[len(refs)-1]
		}
	}
	if !id.MatchString(m.ID) || m.Parent != "" && !id.MatchString(m.Parent) {
		return Message{}, Invalid
	}
	return m, nil
}

func providerContent(subject, text string) (string, string, string) {
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf)
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return mime.QEncoding.Encode("utf-8", subject), "Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\nMIME-Version: 1.0\r\nContent-Transfer-Encoding: quoted-printable\r\n", buf.String()
}

// Metadata FETCH attributes may be reordered by the server.
var providerFetch = regexp.MustCompile(`^\* [0-9]+ FETCH \((.*)\)$`)
var providerAttr = regexp.MustCompile(`^(UID [0-9]+|RFC822\.SIZE [0-9]+|INTERNALDATE "[^"]+")($| )`)

func providerMetadata(line string) []string {
	fields := providerFetch.FindStringSubmatch(line)
	if fields == nil {
		return nil
	}
	rest := fields[1]
	result := make([]string, 5)
	for range 3 {
		m := providerAttr.FindStringSubmatch(rest)
		if m == nil {
			return nil
		}
		k, v, _ := strings.Cut(m[1], " ")
		switch k {
		case "UID":
			result[1] = v
		case "INTERNALDATE":
			result[2] = strings.Trim(v, "\"")
		case "RFC822.SIZE":
			result[4] = v
		}
		rest = rest[len(m[0]):]
	}
	if rest != "" || result[1] == "" || result[2] == "" || result[4] == "" {
		return nil
	}
	return result
}
