package auth

import (
	"bytes"
	"fmt"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// unusableBody words the failure for an OAuth response body that could not be
// read whole, or is over the cap (cli#3882, cli#3896). The bytes never print.
// request names the call, for an error status; reply names what came back, for
// a success status, where nothing was an "error response".
func unusableBody(request, reply string, status int, success bool, rerr error) string {
	note := api.OversizedBodyNote
	if rerr != nil {
		note = "(" + api.UnreadableBodyNote + ")"
		if success {
			note = "(the response body could not be read)"
		}
	}
	if success {
		return fmt.Sprintf("%s could not be used: HTTP %d %s", reply, status, note)
	}
	return fmt.Sprintf("%s returned HTTP %d %s", request, status, note)
}

// echoedBodyRunes bounds a server's error body quoted in a message.
const echoedBodyRunes = 256

// echoedBody is a server's error body as one short line: it can neither act on
// a terminal, start a line of its own, nor flood it (cli#3896).
func echoedBody(body []byte) string {
	return output.SafeLine(string(bytes.TrimSpace(body)), echoedBodyRunes)
}
