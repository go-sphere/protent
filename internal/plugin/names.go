package plugin

import (
	"strings"
	"unicode"

	"github.com/go-openapi/inflect"
)

// rules are the pluralization rules of ent, with its acronyms.
var rules = func() *inflect.Ruleset {
	r := inflect.NewDefaultRuleset()
	for _, w := range []string{
		"ACL", "API", "ASCII", "AWS", "CPU", "CSS", "DNS", "EOF", "GB", "GUID",
		"HCL", "HTML", "HTTP", "HTTPS", "ID", "IP", "JSON", "KB", "LHS", "MAC",
		"MB", "QPS", "RAM", "RHS", "RPC", "SLA", "SMTP", "SQL", "SSH", "SSO",
		"TCP", "TLS", "TTL", "UDP", "UI", "UID", "URI", "URL", "UTF8", "UUID",
		"VM", "XML", "XMPP", "XSRF", "XSS",
	} {
		r.AddAcronym(w)
	}
	return r
}()

// tableName returns the name ent gives the table of a type, so that a message
// can take over a table of ent: the plural in snake case.
func tableName(goName string) string {
	s := rules.Pluralize(goName)
	var b strings.Builder
	last := 0 // where the last underscore was added
	for i := range len(s) {
		r := rune(s[i])
		// An underscore goes before an upper case letter that starts a word:
		// UserInfo, or the P of HTTPServer. It never goes before the last letter.
		if i > 0 && i < len(s)-1 && unicode.IsUpper(r) {
			prev, next := rune(s[i-1]), rune(s[i+1])
			if unicode.IsLower(prev) || last != i-1 && unicode.IsLower(next) && unicode.IsLetter(prev) {
				last = i
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
