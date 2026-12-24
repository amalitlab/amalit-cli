package api

// TaskWeightServerFloor is the server floor of the task weight, the worker's own open-task limit and
// the Agent's weight expression (hadron-cli#4407, hadron-server#8214): the UTC day that server PR
// merged to main, the house convention for a floor (merged is not necessarily served). One date for
// every read that carries them (`agent get`, `team worker get`, `team task get`, `team worker load`)
// and their tests, so the refusal and the output cannot name different days.
const TaskWeightServerFloor = "2026-12-23"
