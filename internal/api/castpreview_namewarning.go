package api

import (
	"context"
	"reflect"
	"strings"

	"github.com/Khan/genqlient/graphql"
)

// nameWarningSelection is the one selection the cast previews carry that a server before hadron-server#1620
// (cor:agt:020:02) does not know: `CastWorkerPreview.nameWarning`, the all-one-case warning (cli#3926). The generated
// documents indent every selection with two tabs, so the field is found by that exact line.
const nameWarningSelection = "\n\t\tnameWarning"

// WithNameWarningFallback wraps a client so a cast preview against an older server still works: the framework's exact
// missing-field refusal of `nameWarning` is answered by one retry of the same document minus that one selection (its
// operation, variables and other selections stay identical), and the answer then has no warning. Any other error, and
// a refusal of any other field, comes back as it was.
//
// Removal: delete this wrapper, its two call sites in internal/cmd/team/staffing_instruction.go and its tests once no
// supported server predates hadron-server#1620 (the server version that carries nameWarning is v0.107.0).
func WithNameWarningFallback(c graphql.Client) graphql.Client { return nameWarningFallbackClient{c} }

type nameWarningFallbackClient struct{ graphql.Client }

func (c nameWarningFallbackClient) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	observedCtx, shape := WithGraphQLErrorShape(ctx)
	err := c.Client.MakeRequest(observedCtx, req, resp)
	if err == nil || shape.HadNullEntry() || !IsFrameworkValidationOnlyFor(err, "nameWarning") {
		return err
	}
	if strings.Count(req.Query, nameWarningSelection) != 1 {
		return err
	}
	// Data must be a non-nil pointer to decode into; anything else is not a document this fallback knows.
	if t := reflect.TypeOf(resp.Data); t == nil || t.Kind() != reflect.Pointer || reflect.ValueOf(resp.Data).IsNil() {
		return err
	}
	// The refusal is a validation error: the server raised it before executing anything, so the retry cannot
	// repeat an effect (an instructed preview records its claim event only once the operation runs).
	legacy := *req
	legacy.Query = strings.Replace(req.Query, nameWarningSelection, "", 1)
	// A failed request may have populated partial data; never reuse it on the retry.
	fresh := reflect.New(reflect.TypeOf(resp.Data).Elem())
	answer := &graphql.Response{Data: fresh.Interface()}
	if retryErr := c.Client.MakeRequest(ctx, &legacy, answer); retryErr != nil {
		return retryErr
	}
	reflect.ValueOf(resp.Data).Elem().Set(fresh.Elem())
	// The first answer's refusal is not the answer: carry the retry's errors and extensions, not the refused ones.
	resp.Errors, resp.Extensions = answer.Errors, answer.Extensions
	return nil
}
