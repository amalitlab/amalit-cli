package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// cli#4359: a ticker's owner and a subscription's creator are TickerActorRef,
// whose name, handle and urn are null when the reader may not see them.

func tickerWithOwner4359(owner string) string {
	return strings.Replace(tickerFixture, `"owner":null`, `"owner":`+owner, 1)
}

func ownerCases4359() []struct{ name, owner, want string } {
	return []struct{ name, owner, want string }{
		{"name", `{"id":"u1","name":"Ada","handle":"ada","urn":"hrn:user:ada"}`, "owner Ada ·"},
		{"handle", `{"id":"u1","name":null,"handle":"ada","urn":"hrn:user:ada"}`, "owner ada ·"},
		{"urn", `{"id":"u1","name":null,"handle":null,"urn":"hrn:worker:acme.com:t:w"}`, "owner hrn:worker:acme.com:t:w ·"},
		{"id", `{"id":"u1","name":null,"handle":null,"urn":null}`, "owner u1 ·"},
		{"empty name", `{"id":"u1","name":"","handle":null,"urn":null}`, "owner u1 ·"},
	}
}

func TestTickerNullOwnerNameText4359(t *testing.T) {
	for _, c := range ownerCases4359() {
		fx := tickerWithOwner4359(c.owner)
		for _, cmd := range []string{"get", "list"} {
			t.Run(c.name+"/"+cmd, func(t *testing.T) {
				responses := map[string]string{
					"GetTicker":         `{"data":{"ticker":` + fx + `}}`,
					"ListTickersPage":   `{"data":{"tickersPage":{"total":1,"hasMore":false,"items":[` + fx + `]}}}`,
					"TickerSubscribers": `{"data":{"ticker":{"subscribers":{"items":[],"hasNextPage":false,"endCursor":null}}}}`,
					"TeamAppIdentity":   `{"data":{"app":{"id":"app1","urn":"hrn:app:acme.com:ops","name":"Ops"}}}`,
				}
				url, _ := server3944(t, nil, responses)
				args := []string{"ticker", cmd}
				if cmd == "get" {
					args = append(args, tickerID3944)
				} else {
					args = append(args, "--app", "acme.com:ops")
				}
				out, err := run3944(t, url, args...)
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				if !strings.Contains(out, c.want) {
					t.Errorf("want %q in:\n%s", c.want, out)
				}
				if strings.Contains(out, "owner  ") || strings.Contains(out, "null") || strings.Contains(out, "<nil>") {
					t.Errorf("an empty or null owner cell:\n%s", out)
				}
			})
		}
	}
}

func TestTickerNullOwnerNameJSON4359(t *testing.T) {
	fx := tickerWithOwner4359(`{"id":"u1","name":null,"handle":"ada","urn":null}`)
	responses := map[string]string{
		"GetTicker":         `{"data":{"ticker":` + fx + `}}`,
		"ListTickersPage":   `{"data":{"tickersPage":{"total":1,"hasMore":false,"items":[` + fx + `]}}}`,
		"TickerSubscribers": `{"data":{"ticker":{"subscribers":{"items":[{"id":"s1","worker":{"id":"w1","name":"Wes","urn":null},"createdBy":{"id":"u2","name":null,"handle":null,"urn":null},"viaGrant":false,"createdAt":"2026-10-19T00:00:00Z","endedAt":null,"endedReason":null}],"hasNextPage":false,"endCursor":null}}}}`,
		"TeamAppIdentity":   `{"data":{"app":{"id":"app1","urn":"hrn:app:acme.com:ops","name":"Ops"}}}`,
	}
	url, _ := server3944(t, nil, responses)
	check := func(raw string, owner, sub map[string]any) {
		t.Helper()
		if owner["id"] != "u1" || owner["name"] != nil || owner["handle"] != "ada" || owner["urn"] != nil {
			t.Errorf("the owner keeps the server's nulls, no fallback: %v", owner)
		}
		cb, _ := sub["createdBy"].(map[string]any)
		if _, has := cb["handle"]; has || cb["id"] != "u2" || cb["name"] != nil || cb["urn"] != nil {
			t.Errorf("createdBy keeps the server's nulls and reports no handle key (it is not selected): %v\n%s", cb, raw)
		}
	}
	out, err := run3944(t, url, "ticker", "get", tickerID3944, "--json")
	if err != nil {
		t.Fatal(err, out)
	}
	var got struct {
		Owner       map[string]any   `json:"owner"`
		Subscribers []map[string]any `json:"subscribers"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Subscribers) != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
	check(out, got.Owner, got.Subscribers[0])
	out, err = run3944(t, url, "ticker", "list", "--app", "acme.com:ops", "--json")
	if err != nil {
		t.Fatal(err, out)
	}
	var list []struct {
		Owner       map[string]any   `json:"owner"`
		Subscribers []map[string]any `json:"subscribers"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 1 || len(list[0].Subscribers) != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
	check(out, list[0].Owner, list[0].Subscribers[0])
}

// A server older than the handle field refuses it at validation; the read is
// resent without it and still prints the owner (cli#3944 pattern).
func TestTickerOwnerHandleOldServer4359(t *testing.T) {
	fx := strings.Replace(tickerFixture, `"owner":null`, `"owner":{"id":"u1","name":"Ada","urn":null}`, 1)
	responses := map[string]string{
		"GetTicker":         `{"data":{"ticker":` + fx + `}}`,
		"ListTickersPage":   `{"data":{"tickersPage":{"total":1,"hasMore":false,"items":[` + fx + `]}}}`,
		"TickerSubscribers": `{"data":{"ticker":{"subscribers":{"items":[],"hasNextPage":false,"endCursor":null}}}}`,
		"TeamAppIdentity":   `{"data":{"app":{"id":"app1","urn":"hrn:app:acme.com:ops","name":"Ops"}}}`,
	}
	for _, typ := range []string{"ActorRef", "TickerActorRef"} {
		for _, cmd := range []string{"get", "list"} {
			t.Run(typ+"/"+cmd, func(t *testing.T) {
				url, calls := server3944(t, []string{typ + ".handle"}, responses)
				args := []string{"ticker", cmd}
				if cmd == "get" {
					args = append(args, tickerID3944)
				} else {
					args = append(args, "--app", "acme.com:ops")
				}
				out, err := run3944(t, url, args...)
				if err != nil || !strings.Contains(out, "owner Ada ·") {
					t.Fatalf("%v\n%s", err, out)
				}
				first := (*calls)[0]
				if !strings.Contains(first.query, "handle") {
					t.Errorf("the first request asks for the handle: %s", first.query)
				}
				retried := false
				for _, c := range *calls {
					if c.op == first.op && !strings.Contains(c.query, "handle") {
						retried = true
					}
				}
				if !retried {
					t.Errorf("%s is resent without the handle", first.op)
				}
			})
		}
	}
}
