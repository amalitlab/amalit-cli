package gqltypes

// AuthoredWithInput is the authored-node claim the CLI sends: a task and the
// revision it was read at. hadron-server 4f2443003a made revision optional and
// added reason, for a claim of no task. No command sends that yet (#3980), and
// the generated type would put an explicit "reason": null in every claim, which
// a server without the field refuses.
type AuthoredWithInput struct {
	Task     string `json:"task"`
	Revision int    `json:"revision"`
}
