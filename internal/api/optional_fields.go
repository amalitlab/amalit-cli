package api

import (
	"context"
	"regexp"
	"sync"
	"time"

	"github.com/Khan/genqlient/graphql"
)

// DropUnknownFields lets one document serve a server that predates some of the
// fields it selects (hadron-cli#3944). When the server rejects the document at
// validation and names one of fields, the request is sent once more without the
// named ones. Validation precedes execution, so nothing was read or written and
// a mutation is safe to resend. A dropped field is absent from the answer.
//
// Each field is "Type.field". Only the name is used to find the selection (a
// document is text, and the type of a selection is not in it), so a document
// wrapped here must select each of its names once: a test per caller pins that
// (cli#4220 F2). Do not use it for a write whose INPUT needs the new server:
// that must be refused, not sent with a narrower answer.
//
// At most one request is resent, and only for a rejection that is nothing but
// pathless unknown-field validation errors, at least one naming one of fields
// (see rejected). The client answers from the first request in every other case.
//
// A client that lives across calls (the host poller) remembers a rejection for
// dropReprobeEvery and sends the next requests without the field at once, so an
// old server costs one request a poll, not two (cli#4220 F3). After that it asks
// again, so a server that was upgraded is noticed.
func DropUnknownFields(c graphql.Client, fields ...string) graphql.Client {
	return &droppingClient{inner: c, fields: fields, now: time.Now, until: map[string]time.Time{}}
}

// dropReprobeEvery is how long a rejected field stays dropped on one client.
const dropReprobeEvery = 5 * time.Minute

type droppingClient struct {
	inner  graphql.Client
	fields []string
	now    func() time.Time

	mu    sync.Mutex
	until map[string]time.Time // field name -> when to ask for it again
}

var cannotQueryRE = regexp.MustCompile(`^Cannot query field "([^"]+)" on type "([^"]+)"`)

func (d *droppingClient) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	first := req
	if known := d.remembered(); len(known) > 0 {
		pre := *req
		for _, name := range known {
			pre.Query = withoutField(pre.Query, name)
		}
		first = &pre
	}
	err := d.inner.MakeRequest(ctx, first, resp)
	drop := d.rejected(err)
	if len(drop) == 0 {
		return err
	}
	d.remember(drop)
	again := *first
	for _, name := range drop {
		again.Query = withoutField(again.Query, name)
	}
	resp.Errors = nil
	return d.inner.MakeRequest(ctx, &again, resp)
}

// remembered is the names still dropped from the last rejection.
func (d *droppingClient) remembered() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	now := d.now()
	for name, until := range d.until {
		if now.Before(until) {
			out = append(out, name)
		} else {
			delete(d.until, name)
		}
	}
	return out
}

func (d *droppingClient) remember(names []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	until := d.now().Add(dropReprobeEvery)
	for _, n := range names {
		d.until[n] = until
	}
}

// rejected is the names of d's fields that err's envelope rejects. Every error
// must be a pathless unknown-field validation rejection, so a resolver's
// refusal, a transport failure or an envelope that arrived in a 5xx is never
// resent. An unknown field that is NOT d's rides along: only d's names are
// dropped, and the caller meets the other rejection on the resend (the wake read
// does, then falls back from the alarm field, cli#3944).
func (d *droppingClient) rejected(err error) []string {
	list := graphQLErrors(err)
	if len(list) == 0 || FromNon200Envelope(err) {
		return nil
	}
	var out []string
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || extensionCode(e) != "GRAPHQL_VALIDATION_FAILED" {
			return nil
		}
		m := cannotQueryRE.FindStringSubmatch(e.Message)
		if m == nil {
			return nil
		}
		for _, f := range d.fields {
			if f == m[2]+"."+m[1] {
				out = append(out, m[1])
			}
		}
	}
	return out
}

// withoutField removes every selection of name from a document: the name with
// its alias before it, its arguments and directives, and its block when it has
// one. A name inside a string, a comment or an argument list, a variable of that
// name ($name), and a selection that is only ALIASED to name (name: other) are
// left alone (cli#4220 F2).
func withoutField(query, name string) string {
	for {
		start, end, ok := findSelection(query, name)
		if !ok {
			return query
		}
		query = query[:start] + query[end:]
	}
}

func isNameRune(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// skipString returns the index after the string literal that starts at i.
func skipString(q string, i int) int {
	if len(q) >= i+3 && q[i:i+3] == `"""` {
		for j := i + 3; j+3 <= len(q); j++ {
			if q[j] == '\\' {
				j++
				continue
			}
			if q[j:j+3] == `"""` {
				return j + 3
			}
		}
		return len(q)
	}
	for j := i + 1; j < len(q); j++ {
		switch q[j] {
		case '\\':
			j++
		case '"':
			return j + 1
		}
	}
	return len(q)
}

// skipSpace skips white space, commas and # comments (all insignificant in GraphQL).
func skipSpace(q string, i int) int {
	for i < len(q) {
		switch {
		case q[i] == ' ' || q[i] == '\t' || q[i] == '\r' || q[i] == '\n' || q[i] == ',':
			i++
		case q[i] == '#':
			for i < len(q) && q[i] != '\n' {
				i++
			}
		default:
			return i
		}
	}
	return i
}

// skipGroup returns the index after the group that opens at i with open, which
// matches close; strings inside it are skipped.
func skipGroup(q string, i int, open, close byte) int {
	depth := 0
	for j := i; j < len(q); j++ {
		switch q[j] {
		case '"':
			j = skipString(q, j) - 1
		case '#':
			for j < len(q) && q[j] != '\n' {
				j++
			}
		case open:
			depth++
		case close:
			if depth--; depth == 0 {
				return j + 1
			}
		}
	}
	return len(q)
}

// findSelection is the first selection of name outside strings, comments and
// argument lists, as the half-open range to cut.
func findSelection(q, name string) (start, end int, ok bool) {
	paren := 0
	for i := 0; i < len(q); i++ {
		switch c := q[i]; {
		case c == '"':
			i = skipString(q, i) - 1
		case c == '#':
			for i < len(q) && q[i] != '\n' {
				i++
			}
		case c == '(':
			paren++
		case c == ')':
			paren--
		case isNameRune(c):
			j := i
			for j < len(q) && isNameRune(q[j]) {
				j++
			}
			word := q[i:j]
			isVar := i > 0 && q[i-1] == '$'
			if word != name || paren > 0 || isVar {
				i = j - 1
				continue
			}
			after := skipSpace(q, j)
			if after < len(q) && q[after] == ':' { // `name: other`: the alias of another field
				i = j - 1
				continue
			}
			// the alias before it: `alias: name`
			begin := i
			if b := backSpace(q, i); b > 0 && q[b-1] == ':' {
				k := backSpace(q, b-1)
				w := k
				for w > 0 && isNameRune(q[w-1]) {
					w--
				}
				if w < k {
					begin = w
				}
			}
			stop := j
			for {
				next := skipSpace(q, stop)
				switch {
				case next < len(q) && q[next] == '(':
					stop = skipGroup(q, next, '(', ')')
					continue
				case next < len(q) && q[next] == '@':
					k := next + 1
					for k < len(q) && isNameRune(q[k]) {
						k++
					}
					stop = k
					continue
				case next < len(q) && q[next] == '{':
					stop = skipGroup(q, next, '{', '}')
				}
				break
			}
			return begin, stop, true
		}
	}
	return 0, 0, false
}

// backSpace returns the index just after the last non-space byte before i. It does not
// read back over a comment between an alias and its name: a document with one there is not cut as an alias.
func backSpace(q string, i int) int {
	for i > 0 && (q[i-1] == ' ' || q[i-1] == '\t' || q[i-1] == '\r' || q[i-1] == '\n' || q[i-1] == ',') {
		i--
	}
	return i
}
