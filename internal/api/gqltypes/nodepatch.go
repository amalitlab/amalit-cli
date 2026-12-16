package gqltypes

import "encoding/json"

// NodeClassificationPatch is updateNodes' shared patch (hadron-cli#4068). It is
// bound rather than generated because each field has more wire states than
// genqlient's optional pointer. A nil field is omitted and preserves the stored
// value. Tags is a pointer so that an empty list is sent (it clears); ObjectType
// and Seq are raw JSON so that an explicit null can be sent (it clears).
type NodeClassificationPatch struct {
	NodeType   *string         `json:"nodeType,omitempty"`
	Tags       *[]string       `json:"tags,omitempty"`
	ObjectType json.RawMessage `json:"objectType,omitempty"`
	Seq        json.RawMessage `json:"seq,omitempty"`
}
