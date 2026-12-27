package bootpreview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
)

// ValidationRead captures the original envelope before typed unmarshalling.
// Any partial data, path, mixed error, wrong type or non-validation
// failure excludes the one documented legacy fallback. This is local to the
// two opt-in preview operations, never a shared retry policy.
type ValidationRead struct {
	graphql.Client
	operation     string
	data          bool
	invalidErrors bool
	raw           json.RawMessage
}

func (c *ValidationRead) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	c.operation = req.OpName
	var raw json.RawMessage
	captured := graphql.Response{Data: &raw}
	observedCtx, shape := api.WithGraphQLErrorShape(ctx)
	err := c.Client.MakeRequest(observedCtx, req, &captured)
	c.invalidErrors = shape.HadNullEntry()
	// Both absent and explicit null carry no data values. Any nonnull
	// JSON shape excludes fallback, even an empty object.
	c.raw = raw
	c.data = len(bytes.TrimSpace(raw)) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
	resp.Errors = captured.Errors
	resp.Extensions = captured.Extensions
	if err != nil {
		return err
	}
	if len(raw) > 0 {
		return json.Unmarshal(raw, resp.Data)
	}
	return nil
}

// MissingField reports that err is, exactly, the one documented refusal of an old provider: the single field
// bootPromptServe missing from type typ. It is MissingFields restricted to that one field.
func (c *ValidationRead) MissingField(err error, operation, typ string) bool {
	allowed := ((operation == "AppAgentEffectiveRoster" || operation == "AppAgentEffectiveRosterBase") && typ == "AppAgent") || (operation == "GetWorkerBootPromptServe" && typ == "Worker")
	if !allowed {
		return false
	}
	fields, ok := c.MissingFields(err, operation)
	return ok && len(fields) == 1 && fields["bootPromptServe"]
}

// MissingFields reports the fields an old server refused, when err is nothing but that: a validation refusal with no
// data and no path, every error of the form `Cannot query field "<f>" on type "<T>".` (with the validator's optional
// suggestion) for one of the documented pairs. It returns false for anything else, so no other failure is retried.
// cli#4542 adds App.mainAgent to the listing's document: a server before it names only mainAgent; one before
// bootPromptServe too names both.
func (c *ValidationRead) MissingFields(err error, operation string) (map[string]bool, bool) {
	known := map[string]string{"bootPromptServe": "AppAgent", "mainAgent": "App"}
	if operation == "GetWorkerBootPromptServe" {
		known = map[string]string{"bootPromptServe": "Worker"}
	} else if operation != "AppAgentEffectiveRoster" && operation != "AppAgentEffectiveRosterBase" {
		return nil, false
	}
	if operation == "AppAgentEffectiveRosterBase" {
		delete(known, "mainAgent")
	}
	if c.operation != operation || c.data || c.invalidErrors {
		return nil, false
	}
	var list gqlerror.List
	var httpErr *graphql.HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.StatusCode != 400 || httpErr.Response.Data != nil {
			return nil, false
		}
		list = httpErr.Response.Errors
	} else if !errors.As(err, &list) {
		return nil, false
	}
	if len(list) == 0 {
		return nil, false
	}
	fields := map[string]bool{}
	for _, e := range list {
		if e == nil || len(e.Path) > 0 || e.Extensions["code"] != "GRAPHQL_VALIDATION_FAILED" {
			return nil, false
		}
		matched := false
		for field, typ := range known {
			plain := `Cannot query field "` + field + `" on type "` + typ + `".`
			if e.Message == plain || (strings.HasPrefix(e.Message, plain+` Did you mean "`) && strings.HasSuffix(e.Message, `"?`)) {
				fields[field], matched = true, true
			}
		}
		if !matched {
			return nil, false
		}
	}
	return fields, true
}

// AppHasField reports whether the app object of the last successful response carried the key `field`, even as null:
// a server that has the field answers it, an old one (or a fixture) leaves it out. cli#4542.
func (c *ValidationRead) AppHasField(field string) bool {
	var d struct {
		App map[string]json.RawMessage `json:"app"`
	}
	if json.Unmarshal(c.raw, &d) != nil {
		return false
	}
	_, ok := d.App[field]
	return ok
}
