package memory

import (
	"encoding/json"
	"testing"
)

// hadron-cli#4045: a vectorIndex object the command cannot read whole is unreadable, never
// shown with a count it did not get.
func TestParseVectorIndexMalformedIsUnreadable4045(t *testing.T) {
	for name, raw := range map[string]string{
		"no indexed":      `{"waiting":0,"failed":0}`,
		"no waiting":      `{"indexed":1,"failed":0}`,
		"no failed":       `{"indexed":1,"waiting":0}`,
		"a null count":    `{"indexed":null,"waiting":0,"failed":0}`,
		"a wrong type":    `{"indexed":"1","waiting":0,"failed":0}`,
		"not an object":   `[]`,
		"an empty object": `{}`,
	} {
		v := parseVectorIndex(json.RawMessage(raw), false, "", true)
		if v == nil || v.status != vectorIndexUnreadable || string(v.raw) != "null" || v.index != nil {
			t.Errorf("%s: want unreadable with a null value, got %+v", name, v)
		}
	}
}
