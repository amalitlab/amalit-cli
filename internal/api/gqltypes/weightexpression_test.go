package gqltypes

import (
	"encoding/json"
	"testing"
)

// The three wire forms of the weight expression (cli#4407), and the zero value, which is NOT a clear.
func TestWeightExpressionInputWireForms(t *testing.T) {
	for name, tc := range map[string]struct {
		in   WeightExpressionInput
		want string
	}{
		"text":       {WeightExpressionInput{Text: ` {"var":"task.weight"}` + "\n"}, `" {\"var\":\"task.weight\"}\n"`},
		"clear":      {WeightExpressionInput{Clear: true}, `null`},
		"clear wins": {WeightExpressionInput{Text: "x", Clear: true}, `null`},
		"zero value": {WeightExpressionInput{}, `""`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(&tc.in)
			if err != nil || string(got) != tc.want {
				t.Fatalf("got %s (%v), want %s", got, err, tc.want)
			}
		})
	}
}
