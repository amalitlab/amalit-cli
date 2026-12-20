// Package cmd stands in for the CLI's commands.
package cmd

import (
	"encoding/json"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

func listAgents(mine bool) error {
	return gen.Agents(&gen.AgentFilter{OwnedByMe: &mine})
}

func createThing(raw []byte) error {
	var in gen.ThingInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	return nil
}

var _, _ = listAgents, createThing
