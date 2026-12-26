package gqltypes

// NodeEdgeInput is one edge of a node write's edge list (createNode, updateNode
// and the review, spec and task node writes: input.edges). It is hand-authored
// because the generated struct tags every optional field without omitempty, and
// `type` must be omitted when no writer chose one, never sent as null (cli#3919):
// the server gives an omitted type `relation` on create, and a server older than
// hadron-server#6773 refuses a request that contains the field at all, so a
// script that never names a type keeps working against it.
//
// The other optional fields keep their generated wire shape (null when unset),
// byte for byte, so this type changes nothing but `type`.
type NodeEdgeInput struct {
	Description *string `json:"description"`
	IsRunnable  *bool   `json:"isRunnable"`
	Loc         *string `json:"loc"`
	Name        *string `json:"name"`
	TargetRef   string  `json:"targetRef"`
	// Type is the edge's free-string type (cor:dmo:060:03). Nothing routes on it:
	// routing still goes by the name next[.*].
	Type *string `json:"type,omitempty"`
}
