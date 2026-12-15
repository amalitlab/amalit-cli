package api

import (
	"strings"
	"testing"
)

// The cap itself is whole; one byte more hands back no prefix (cli#3896).
func TestReadBoundedBodyAtTheCap3896(t *testing.T) {
	body, oversized, err := ReadBoundedBody(strings.NewReader(strings.Repeat("a", plainFaultReadCap)))
	if err != nil || oversized || len(body) != plainFaultReadCap {
		t.Errorf("at the cap: %d bytes, oversized %v, err %v; want the whole body", len(body), oversized, err)
	}
	body, oversized, err = ReadBoundedBody(strings.NewReader(strings.Repeat("a", plainFaultReadCap+1)))
	if err != nil || !oversized || body != nil {
		t.Errorf("over the cap: %d bytes, oversized %v, err %v; want nil, true, nil", len(body), oversized, err)
	}
}
