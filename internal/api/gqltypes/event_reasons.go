package gqltypes

import "encoding/json"

// EventReasons is the `eventReasons` input of the ticker writes (hadron-cli#3944
// over hadron-server#6311). Like AlarmReasons it is tri-state: omitted keeps,
// a list sets, and an EMPTY list clears, which a plain []string with omitempty
// would drop.
type EventReasons []string

func (e EventReasons) MarshalJSON() ([]byte, error) {
	if e == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(e))
}
