package team

import (
	"context"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

// readWorkerOpenTaskLimit reads Worker.openTaskLimit in its own operation (cli#4407,
// hadron-server#8214), so the shared worker lookup keeps its wire shape. Only a server that rejects the
// field, and nothing else, reads as null; any other error is returned, never turned into an
// old-server-looking null.
func readWorkerOpenTaskLimit(ctx context.Context, client graphql.Client, id string) (*int, error) {
	resp, err := gen.GetWorkerOpenTaskLimit(ctx, client, id)
	if err != nil {
		if api.IsGraphQLValidationOnlyFor(err, "openTaskLimit") {
			return nil, nil
		}
		return nil, api.MapError(err)
	}
	if resp.Worker == nil {
		return nil, nil
	}
	return resp.Worker.OpenTaskLimit, nil
}
