package api

import (
	"context"
	"regexp"
	"strings"

	"github.com/Khan/genqlient/graphql"
)

// DropUnknownFields lets one document serve a server that predates some of the
// fields it selects (hadron-cli#3944). When the server rejects the document at
// validation and names one of fields, the request is sent once more without the
// named ones. Validation precedes execution, so nothing was read or written and
// a mutation is safe to resend. A dropped field is absent from the answer.
//
// Each field is "Type.field". Do not use it for a write whose INPUT needs the
// new server: that must be refused, not sent with a narrower answer.
func DropUnknownFields(c graphql.Client, fields ...string) graphql.Client {
	return &droppingClient{inner: c, fields: fields}
}

type droppingClient struct {
	inner  graphql.Client
	fields []string
}

var cannotQueryRE = regexp.MustCompile(`^Cannot query field "([^"]+)" on type "([^"]+)"`)

func (d *droppingClient) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	err := d.inner.MakeRequest(ctx, req, resp)
	drop := d.rejected(err)
	if len(drop) == 0 {
		return err
	}
	again := *req
	for _, name := range drop {
		again.Query = withoutField(again.Query, name)
	}
	resp.Errors = nil
	return d.inner.MakeRequest(ctx, &again, resp)
}

// rejected is the names of d's fields that err's envelope rejects. Every error
// must be a pathless unknown-field rejection, so a resolver's refusal, a
// transport failure or an envelope that arrived in a 5xx is never resent.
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

// withoutField removes every selection of name from a document, with its block
// when it has one.
func withoutField(query, name string) string {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
	for {
		loc := re.FindStringIndex(query)
		if loc == nil {
			return query
		}
		end := loc[1]
		if rest := strings.TrimLeft(query[end:], " \t\r\n"); strings.HasPrefix(rest, "{") {
			depth := 0
			for i := len(query) - len(rest); i < len(query); i++ {
				if query[i] == '{' {
					depth++
				} else if query[i] == '}' {
					if depth--; depth == 0 {
						end = i + 1
						break
					}
				}
			}
		}
		query = query[:loc[0]] + query[end:]
	}
}
