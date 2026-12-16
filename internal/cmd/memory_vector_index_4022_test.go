package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// hadron-cli#4022 (server field: hadron-server#6771): `memory get` shows
// Memory.vectorIndex { indexed waiting failed lastError lastErrorAt } to a manager.
// The server returns null, with no error, to anyone else. The CLI tells four things
// apart: shown, withheld (null), not offered (an older server), and unreadable (the
// server answered this one field with an error while the memory itself read fine),
// and it never reads zeros as "healthy" (cor:rag:010:01, cor:api:280:01).

const vectorIndexLastError4022 = "2026-12-15T10:00:00.000Z"

// vectorMemory4022 is a memory/get answer: class and the vectorIndexEnabled switch
// vary, vectorIndex is the raw JSON of the field ("" leaves the key out).
func vectorMemory4022(class string, enabled bool, vectorIndex string) string {
	m := strings.Replace(memoryJSON, `"class":"knowledge"`, `"class":"`+class+`"`, 1)
	m = strings.TrimSuffix(m, "}")
	m += `,"syncStatus":"NEVER","vectorIndexEnabled":` + map[bool]string{true: "true", false: "false"}[enabled] +
		`,"listedOnMarketplace":false,"createdAt":"2026-06-01T00:00:00Z"`
	if vectorIndex != "" {
		m += `,"vectorIndex":` + vectorIndex
	}
	return m + "}"
}

func vectorGet4022(t *testing.T, ops map[string]string, jsonOut bool) (string, error) {
	t.Helper()
	gql, _ := captureGraphQL(t, ops)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	args := []string{"memory", "get", "acme.com::kb", "--server", gql.URL}
	if jsonOut {
		args = append(args, "--json")
	}
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func vectorGetJSON4022(t *testing.T, ops map[string]string) map[string]any {
	t.Helper()
	out, err := vectorGet4022(t, ops, true)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	return dto
}

func vectorOps4022(memory string) map[string]string {
	return map[string]string{"GetMemoryDetail": `{"data":{"memory":` + memory + `}}`}
}

func vectorWant4022(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("output must contain %q\n%s", w, text)
		}
	}
}

// A manager sees the counts and the last error code and time, in text and --json.
func TestMemoryGetShowsVectorIndex4022(t *testing.T) {
	vi := `{"indexed":120,"waiting":3,"failed":2,"lastError":"timeout","lastErrorAt":"` + vectorIndexLastError4022 + `"}`
	ops := vectorOps4022(vectorMemory4022("knowledge", true, vi))

	text, err := vectorGet4022(t, ops, false)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	vectorWant4022(t, text,
		"vector index: 120 indexed, 3 waiting, 2 failed",
		"last index error: timeout at "+vectorIndexLastError4022)
	// failed includes nodes the server retries by itself: never "permanently".
	if strings.Contains(strings.ToLower(text), "permanent") {
		t.Errorf("failed must not be called permanent\n%s", text)
	}

	dto := vectorGetJSON4022(t, ops)
	idx, _ := dto["vectorIndex"].(map[string]any)
	if dto["vectorIndexStatus"] != "recorded" || idx == nil ||
		idx["indexed"] != float64(120) || idx["waiting"] != float64(3) || idx["failed"] != float64(2) ||
		idx["lastError"] != "timeout" || idx["lastErrorAt"] != vectorIndexLastError4022 || idx["notIndexed"] != false {
		t.Errorf("--json = %v", dto)
	}
}

// No error yet: the last error line is left out, and --json carries nulls.
func TestMemoryGetVectorIndexWithoutErrorHasNoErrorLine4022(t *testing.T) {
	vi := `{"indexed":5,"waiting":0,"failed":0,"lastError":null,"lastErrorAt":null}`
	ops := vectorOps4022(vectorMemory4022("knowledge", true, vi))
	text, err := vectorGet4022(t, ops, false)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	vectorWant4022(t, text, "vector index: 5 indexed, 0 waiting, 0 failed")
	if strings.Contains(text, "last index error") {
		t.Errorf("no failure recorded, no error line\n%s", text)
	}
	idx, _ := vectorGetJSON4022(t, ops)["vectorIndex"].(map[string]any)
	if v, ok := idx["lastError"]; !ok || v != nil {
		t.Errorf("lastError must be present and null: %v", idx)
	}
}

// Withheld (null, no error): text says nothing about indexing; --json carries an
// explicit null and a status a script can read.
func TestMemoryGetVectorIndexWithheld4022(t *testing.T) {
	ops := vectorOps4022(vectorMemory4022("knowledge", true, "null"))
	text, err := vectorGet4022(t, ops, false)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if strings.Contains(strings.ToLower(text), "index") {
		t.Errorf("a withheld field prints nothing about indexing\n%s", text)
	}
	dto := vectorGetJSON4022(t, ops)
	v, present := dto["vectorIndex"]
	if !present || v != nil || dto["vectorIndexStatus"] != "withheld" {
		t.Errorf("--json must carry vectorIndex: null and status withheld: %v", dto)
	}
}

// A server that lacks the field (it refuses the document, or answers without the
// key) does not break the command; --json leaves vectorIndex and its status out.
func TestMemoryGetVectorIndexServerWithoutField4022(t *testing.T) {
	refusal := `{"errors":[{"message":"Cannot query field \"vectorIndex\" on type \"Memory\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	for name, ops := range map[string]map[string]string{
		"validation refusal falls back to the older document": {
			"GetMemoryDetail":              `{"data":null,"errors":` + strings.TrimSuffix(strings.TrimPrefix(refusal, `{"errors":`), "}") + `}`,
			"GetMemoryDetailNoVectorIndex": `{"data":{"memory":` + vectorMemory4022("knowledge", true, "") + `}}`,
		},
		"answer without the key": vectorOps4022(vectorMemory4022("knowledge", true, "")),
	} {
		t.Run(name, func(t *testing.T) {
			text, err := vectorGet4022(t, ops, false)
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if !strings.Contains(text, "KB") || strings.Contains(strings.ToLower(text), "vector index") {
				t.Errorf("the memory prints and says nothing about indexing\n%s", text)
			}
			dto := vectorGetJSON4022(t, ops)
			if _, has := dto["vectorIndex"]; has {
				t.Errorf("--json must leave vectorIndex out: %v", dto)
			}
			if _, has := dto["vectorIndexStatus"]; has {
				t.Errorf("--json must leave vectorIndexStatus out: %v", dto)
			}
		})
	}
}

// The field alone errors while the memory reads fine: the memory still prints and
// says index health could not be read. That is not "withheld".
func TestMemoryGetVectorIndexUnreadable4022(t *testing.T) {
	answer := `{"data":{"memory":` + vectorMemory4022("knowledge", true, "null") + `},` +
		`"errors":[{"message":"index health is unavailable","path":["memory","vectorIndex"]}]}`
	ops := map[string]string{"GetMemoryDetail": answer}

	text, err := vectorGet4022(t, ops, false)
	if err != nil {
		t.Fatalf("the memory read fine, so the command succeeds: %v", err)
	}
	vectorWant4022(t, text, "KB", "vector index: could not be read")

	dto := vectorGetJSON4022(t, ops)
	v, present := dto["vectorIndex"]
	if !present || v != nil || dto["vectorIndexStatus"] != "unreadable" || dto["name"] != "KB" {
		t.Errorf("--json must carry vectorIndex: null and status unreadable beside the memory: %v", dto)
	}
}

// An error anywhere else is still the command's failure.
func TestMemoryGetOtherErrorStillFails4022(t *testing.T) {
	answer := `{"data":{"memory":` + vectorMemory4022("knowledge", true, "null") + `},` +
		`"errors":[{"message":"boom","path":["memory","description"]}]}`
	if _, err := vectorGet4022(t, map[string]string{"GetMemoryDetail": answer}, false); err == nil {
		t.Fatal("an error outside memory.vectorIndex must fail the command")
	}
}

// Zeros are not "healthy": a memory that is not indexed reads all zeros and says
// "not indexed"; a system memory is always indexed whatever its switch says.
func TestMemoryGetVectorIndexNotIndexed4022(t *testing.T) {
	zeros := `{"indexed":0,"waiting":0,"failed":0,"lastError":null,"lastErrorAt":null}`

	off, err := vectorGet4022(t, vectorOps4022(vectorMemory4022("knowledge", false, zeros)), false)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	vectorWant4022(t, off, "vector index: not indexed")
	if strings.Contains(off, "0 indexed") {
		t.Errorf("zeros of a memory that is not indexed are not counts\n%s", off)
	}
	idx, _ := vectorGetJSON4022(t, vectorOps4022(vectorMemory4022("knowledge", false, zeros)))["vectorIndex"].(map[string]any)
	if idx["notIndexed"] != true {
		t.Errorf("--json notIndexed = %v", idx)
	}

	// An indexed memory with nothing stored is a different answer.
	on, _ := vectorGet4022(t, vectorOps4022(vectorMemory4022("knowledge", true, zeros)), false)
	vectorWant4022(t, on, "vector index: 0 indexed, 0 waiting, 0 failed")
	if strings.Contains(on, "not indexed") {
		t.Errorf("an indexed memory is never \"not indexed\"\n%s", on)
	}

	// A system memory is always indexed (cor:rag:010:01), flag or no flag.
	sys, _ := vectorGet4022(t, vectorOps4022(vectorMemory4022("system", false, zeros)), false)
	vectorWant4022(t, sys, "vector index: 0 indexed, 0 waiting, 0 failed")
	if strings.Contains(sys, "not indexed") {
		t.Errorf("a system memory with the flag off is still indexed\n%s", sys)
	}
}

// An error code the CLI does not know prints as the server sent it.
func TestMemoryGetVectorIndexUnknownCodePrintsAsIs4022(t *testing.T) {
	vi := `{"indexed":1,"waiting":0,"failed":1,"lastError":"quota-exceeded-v9","lastErrorAt":"` + vectorIndexLastError4022 + `"}`
	text, err := vectorGet4022(t, vectorOps4022(vectorMemory4022("knowledge", true, vi)), false)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	vectorWant4022(t, text, "last index error: quota-exceeded-v9 at "+vectorIndexLastError4022)
}

// A code with characters that could act on a terminal is quoted, not printed raw.
func TestMemoryGetVectorIndexQuotesUnsafeCode4022(t *testing.T) {
	vi := `{"indexed":1,"waiting":0,"failed":1,"lastError":"bad\u001b[31mcode","lastErrorAt":null}`
	text, err := vectorGet4022(t, vectorOps4022(vectorMemory4022("knowledge", true, vi)), false)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if strings.Contains(text, "\x1b") {
		t.Errorf("a raw escape reached the terminal\n%q", text)
	}
	// The line itself must still be there, with the code escaped, not dropped.
	vectorWant4022(t, text, `last index error: "bad\x1b[31mcode"`)
}

// A non-null subfield that errors nulls vectorIndex and the error is reported below
// it (memory.vectorIndex.failed): that is the same one-field failure, not the
// command's. An error under a sibling that only shares the prefix is not.
func TestMemoryGetVectorIndexSubfieldErrorIsUnreadable4022(t *testing.T) {
	for _, field := range []string{"failed", "indexed", "lastErrorAt"} {
		t.Run(field, func(t *testing.T) {
			answer := `{"data":{"memory":` + vectorMemory4022("knowledge", true, "null") + `},` +
				`"errors":[{"message":"cannot serialize","path":["memory","vectorIndex","` + field + `"]}]}`
			ops := map[string]string{"GetMemoryDetail": answer}
			text, err := vectorGet4022(t, ops, false)
			if err != nil {
				t.Fatalf("the memory read fine, so the command succeeds: %v", err)
			}
			vectorWant4022(t, text, "KB", "vector index: could not be read")
			if dto := vectorGetJSON4022(t, ops); dto["vectorIndexStatus"] != "unreadable" {
				t.Errorf("--json status = %v", dto["vectorIndexStatus"])
			}
		})
	}
}

// One error under vectorIndex and one elsewhere is still the command's failure, and a
// field that only shares the name's prefix is not under it.
func TestMemoryGetVectorIndexMixedErrorsStillFail4022(t *testing.T) {
	for name, errs := range map[string]string{
		"one elsewhere": `[{"message":"a","path":["memory","vectorIndex","failed"]},{"message":"b","path":["memory","description"]}]`,
		"shared prefix": `[{"message":"a","path":["memory","vectorIndexEnabled"]}]`,
		"no path":       `[{"message":"a"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			answer := `{"data":{"memory":` + vectorMemory4022("knowledge", true, "null") + `},"errors":` + errs + `}`
			if _, err := vectorGet4022(t, map[string]string{"GetMemoryDetail": answer}, false); err == nil {
				t.Fatal("an error outside memory.vectorIndex must fail the command")
			}
		})
	}
}
