package api

import (
	"context"
	"testing"
)

// cli#3927: a warning's own `edgeUrn` field (hadron-server#378, edge.create.reverse-exists)
// is kept beside the code and text; one that is not a string is dropped, never the warning.
func TestWarningSinkKeepsTheEdgeURN3927(t *testing.T) {
	client := c962Server(t, `{"data":{"m":true},"extensions":{"warnings":[`+
		`{"path":"m","code":"edge.create.reverse-exists","text":"t","edgeUrn":"hrn:edge:acme.com:kb:a:n:b"},`+
		`{"path":"m","code":"c2","text":"t2"},`+
		`{"path":"m","code":"c3","text":"t3","edgeUrn":5}]}}`)
	ctx, sink := WithWarningSink(context.Background())
	if err := c962Request(ctx, client); err != nil {
		t.Fatal(err)
	}
	got := sink.For("m")
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	if got[0].EdgeURN == nil || *got[0].EdgeURN != "hrn:edge:acme.com:kb:a:n:b" {
		t.Errorf("edgeUrn lost: %+v", got[0])
	}
	if got[1].EdgeURN != nil || got[2].EdgeURN != nil {
		t.Errorf("a missing or non-string edgeUrn must be nil: %+v %+v", got[1], got[2])
	}
}
