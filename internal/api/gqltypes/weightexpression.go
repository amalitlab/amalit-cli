package gqltypes

import "encoding/json"

// WeightExpressionInput is bound rather than generated (cli#4407) because createAgent/updateAgent's weightExpression
// has THREE wire states and genqlient's optional pointer has two: omitted preserves (update) or means none (create),
// text sets, and an explicit null clears (hadron-server#8214). The variable is a *WeightExpressionInput with
// omitempty: a nil pointer is dropped from the wire; a non-nil pointer is always sent, and this type decides WHAT:
// Clear marshals as the 4-byte `null`, anything else as the text exactly as given.
type WeightExpressionInput struct {
	// Text is sent when Clear is false. The CLI guarantees it is not blank; it is otherwise never read.
	Text string
	// Clear sends an explicit null (no expression).
	Clear bool
}

// The zero value is NOT a clear and NOT omitted: it marshals as the empty text, which the server reads as none. The
// CLI never constructs it; weightexpression_test.go pins all three forms.
//
// MarshalJSON implements the wire form described above.
func (w WeightExpressionInput) MarshalJSON() ([]byte, error) {
	if w.Clear {
		return []byte("null"), nil
	}
	return json.Marshal(w.Text)
}
