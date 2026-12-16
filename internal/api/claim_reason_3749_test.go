package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
)

// cli#3749: no server message repeats the claim's reason, in the form GraphQL
// writes a variable in and in a body that did not parse, where that form is
// escaped once more.
func TestServerMessageHidesTheClaimReason3749(t *testing.T) {
	const reason = "say \"no\" \\ <now>\u2028end"
	asJS := `"say \"no\" \\ <now>` + "\u2028" + `end"`
	for name, body := range map[string]string{
		"an unparsed body": `{"errors":[{"message":"got invalid value { reason: ` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(asJS) + ` }; not defined"}]`,
		"a plain one":      `got invalid value { reason: ` + asJS + ` }; not defined`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			client, err := NewClient(srv.URL, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			ask := func(ctx context.Context) string {
				_, err := gen.NodeKind(ctx, client, "x")
				if err == nil {
					t.Fatal("the request must fail")
				}
				return strings.Join(ServerMessages(err), "\n")
			}
			if got := ask(context.Background()); !strings.Contains(got, "<now>") {
				t.Fatalf("control: the message repeats the reason: %q", got)
			}
			got := ask(WithClaimReason(context.Background(), reason))
			if strings.Contains(got, "<now>") || !strings.Contains(got, "(the reason is not shown)") || !strings.Contains(got, "not defined") {
				t.Errorf("message = %q", got)
			}
		})
	}
}
