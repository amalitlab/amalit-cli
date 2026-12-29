package gqltypes

// ReportHostSessionModelInput is reportHostSessionModel's input (cli#4634, amalit-server#9336). It is hand-authored
// because the generated struct sends an unset family and observedVersion as null, and the server's rule is to OMIT
// observedVersion when the host held none ("omit it when that was null"); family is omitted so the server works it
// out from the model.
type ReportHostSessionModelInput struct {
	AppRef          string  `json:"appRef"`
	Family          *string `json:"family,omitempty"`
	LlmModel        string  `json:"llmModel"`
	ObservedAt      string  `json:"observedAt"`
	ObservedVersion *string `json:"observedVersion,omitempty"`
	SessionId       string  `json:"sessionId"`
}
