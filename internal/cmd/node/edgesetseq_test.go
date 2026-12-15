package node

import (
	"encoding/json"
	"testing"
)

// cli#3938: the key exists only on a read that asked for the marker, so
// `node next --json` (which shares nodeDetailDTO and has no marker to fill)
// does not grow a null it cannot honour; a read that did ask prints a number,
// 0 included, or null.
func TestEdgeSetSeqFieldPrintsOnlyWhenRead(t *testing.T) {
	zero, five := 0, 5
	cases := []struct {
		name string
		f    edgeSetSeqField
		want string
	}{
		{"not read: no key", edgeSetSeqField{}, `{}`},
		{"read, null", edgeSetSeqField{read: true}, `{"edgeSetSeq":null}`},
		{"read, 0 is 0", edgeSetSeqField{read: true, seq: &zero}, `{"edgeSetSeq":0}`},
		{"read, 5", edgeSetSeqField{read: true, seq: &five}, `{"edgeSetSeq":5}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(struct {
				E edgeSetSeqField `json:"edgeSetSeq,omitzero"`
			}{tc.f})
			if err != nil || string(b) != tc.want {
				t.Fatalf("got %s (%v), want %s", b, err, tc.want)
			}
		})
	}
	var d nodeDetailDTO
	b, _ := json.Marshal(d)
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	if _, ok := m["edgeSetSeq"]; ok {
		t.Errorf("a DTO that never read the marker must not carry the key: %s", b)
	}
}
