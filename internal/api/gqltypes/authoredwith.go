package gqltypes

// AuthoredWithInput is the claim of the role task a write followed
// (hadron-server#6360, cor:dmo:060:16): a task and the revision it was read at,
// or the task "none" with a reason and no revision. The optional fields are left
// out when nil, never sent as null: a server older than hadron-server#6623
// refuses a request that contains `reason`, and every server refuses a revision
// beside "none".
type AuthoredWithInput struct {
	Task     string  `json:"task"`
	Revision *int    `json:"revision,omitempty"`
	Reason   *string `json:"reason,omitempty"`
}
