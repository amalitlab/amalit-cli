package modelreport

import "testing"

// cli#4634: the host sweep reads a transcript the server recorded, with the native id taken from the file's name.
func TestReadRecordedNamesTheNativeIDFromTheFile(t *testing.T) {
	root := t.TempDir()
	p := write(t, root, nid+".jsonl", claudeLine("claude-opus-5-5", "")+claudeLine("claude-sonnet-5-5", ""))
	got, err := ReadRecorded(p, nil, []string{root})
	if err != nil || got != "claude-sonnet-5-5" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestReadRecordedCodexTriesEachCwd(t *testing.T) {
	root := t.TempDir()
	p := write(t, root, "rollout-2026-12-29T10-00-00-"+nid+".jsonl", codexMeta(nid, "/work/tree")+codexTurn("gpt-5"))
	got, err := ReadRecorded(p, []string{"/elsewhere", "/work/tree"}, []string{root})
	if err != nil || got != "gpt-5" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := ReadRecorded(p, []string{"/elsewhere"}, []string{root}); err == nil || got != "" {
		t.Fatalf("a cwd the header does not name must not read: %q, %v", got, err)
	}
}

// A file whose NAME carries an id its header does not is not read: Read proves the identity, the name only proposes it.
func TestReadRecordedRefusesANameThatLies(t *testing.T) {
	root := t.TempDir()
	p := write(t, root, "99999999-2222-3333-4444-555555555555.jsonl", claudeLine("claude-opus-5-5", ""))
	got, err := ReadRecorded(p, nil, []string{root})
	wantUnavailable(t, got, err)
}

func TestReadRecordedNoIDInTheName(t *testing.T) {
	root := t.TempDir()
	p := write(t, root, "a.jsonl", claudeLine("claude-opus-5-5", ""))
	got, err := ReadRecorded(p, nil, []string{root})
	wantUnavailable(t, got, err)
}
