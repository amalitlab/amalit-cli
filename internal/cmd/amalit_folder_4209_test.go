package cmd

// cli#4209: the per-repo folder is .amalit/ (config.json); .hadron/ is read as
// a fallback. Per directory level the walk looks at .amalit/config.json first,
// then .hadron/config.json; the nearest level with either wins; at one level
// .amalit/ wins whole-file with no merge; a malformed .amalit/config.json is
// reported and does not fall through. `chat config set` edits the file the walk
// found and creates .amalit/config.json only where there is no config.json.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/repoconfig"
)

const (
	nodeA4209 = "hrn:node:acme.com:tc:chats:alpha:messages"
	nodeH4209 = "hrn:node:acme.com:tc:chats:legacy:messages"
)

func cfg4209(node string) string { return `{"handle":"iris","chat":{"node":"` + node + `"}}` }

// repo4209 is a fresh repo root with the given files (path relative to it ->
// content), the process working in root/a/b, and no AMALIT_CHAT_* env.
func repo4209(t *testing.T, files map[string]string) string {
	t.Helper()
	for _, k := range []string{"AMALIT_CHAT_NODE", "AMALIT_CHAT_MEMORY", "AMALIT_CHAT_MESSAGES_LOC", "AMALIT_CHAT_HANDLE"} {
		t.Setenv(k, "")
	}
	root := t.TempDir()
	// The walk goes to the filesystem root: a stray config above t.TempDir()
	// would change what an "absent" case sees, so refuse to run under one.
	repoconfig.Walk(filepath.Dir(root), func(level []repoconfig.Candidate) bool {
		t.Skipf("a config.json above the temp dir would answer for this test: %s", level[0].Path)
		return true
	})
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	return root
}

type show4209 struct {
	Config struct {
		Path        *string  `json:"path"`
		Status      string   `json:"status"`
		AlsoPresent []string `json:"alsoPresent"`
	} `json:"config"`
	Resolved *struct {
		Memory      string `json:"memory"`
		MessagesLoc string `json:"messagesLoc"`
	} `json:"resolved"`
}

func showChat4209(t *testing.T) show4209 {
	t.Helper()
	out, err := runChat(t, "chat", "config", "show", "--json", "--server", "http://127.0.0.1:1")
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	var dto show4209
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("json: %v (%s)", err, out)
	}
	return dto
}

func TestChatReadsAmalitFolder4209(t *testing.T) {
	root := repo4209(t, map[string]string{".amalit/config.json": cfg4209(nodeA4209)})
	dto := showChat4209(t)
	if dto.Config.Status != "loaded" || dto.Config.Path == nil || *dto.Config.Path != filepath.Join(root, ".amalit", "config.json") {
		t.Fatalf("config = %+v", dto.Config)
	}
	if dto.Resolved == nil || !strings.Contains(dto.Resolved.MessagesLoc, "alpha") {
		t.Errorf("resolved = %+v", dto.Resolved)
	}
}

func TestChatHadronOnlyRepoIsUnchanged4209(t *testing.T) {
	root := repo4209(t, map[string]string{".hadron/config.json": cfg4209(nodeH4209)})
	dto := showChat4209(t)
	if dto.Config.Status != "loaded" || *dto.Config.Path != filepath.Join(root, ".hadron", "config.json") || len(dto.Config.AlsoPresent) != 0 {
		t.Fatalf("config = %+v", dto.Config)
	}
	if dto.Resolved == nil || !strings.Contains(dto.Resolved.MessagesLoc, "legacy") {
		t.Errorf("resolved = %+v", dto.Resolved)
	}
}

// One level, both folders: .amalit/ wins whole-file (nothing merged from
// .hadron/), and both are listed with the one used named.
func TestChatBothFoldersAtOneLevel4209(t *testing.T) {
	root := repo4209(t, map[string]string{
		".amalit/config.json": `{"chat":{"node":"` + nodeA4209 + `"}}`,
		".hadron/config.json": `{"handle":"from-hadron","chat":{"node":"` + nodeH4209 + `","identity":"Legacy"}}`,
	})
	dto := showChat4209(t)
	if *dto.Config.Path != filepath.Join(root, ".amalit", "config.json") {
		t.Fatalf("used %s, want .amalit", *dto.Config.Path)
	}
	if len(dto.Config.AlsoPresent) != 1 || dto.Config.AlsoPresent[0] != filepath.Join(root, ".hadron", "config.json") {
		t.Errorf("alsoPresent = %v", dto.Config.AlsoPresent)
	}
	if dto.Resolved == nil || strings.Contains(dto.Resolved.MessagesLoc, "legacy") {
		t.Errorf("a key was read from the losing file: %+v", dto.Resolved)
	}
	out, err := runChat(t, "chat", "config", "show", "--server", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, filepath.Join(root, ".hadron", "config.json")) || !strings.Contains(out, "not used") {
		t.Errorf("human view does not list the second file: %q", out)
	}
}

// The nearest level with either folder wins, whichever folder it is.
func TestChatNearestLevelWins4209(t *testing.T) {
	root := repo4209(t, map[string]string{
		".amalit/config.json":   cfg4209(nodeA4209),
		"a/.hadron/config.json": cfg4209(nodeH4209),
	})
	dto := showChat4209(t)
	if *dto.Config.Path != filepath.Join(root, "a", ".hadron", "config.json") {
		t.Fatalf("used %s, want the nearer .hadron", *dto.Config.Path)
	}
}

// A malformed .amalit/config.json is reported and does NOT fall through to a
// valid .hadron/config.json beside it.
func TestChatMalformedAmalitDoesNotFallThrough4209(t *testing.T) {
	root := repo4209(t, map[string]string{
		".amalit/config.json": `{"chat": {`,
		".hadron/config.json": cfg4209(nodeH4209),
	})
	dto := showChat4209(t)
	if dto.Config.Status != "malformed" || *dto.Config.Path != filepath.Join(root, ".amalit", "config.json") {
		t.Fatalf("config = %+v", dto.Config)
	}
	if dto.Resolved != nil {
		t.Errorf("coordinates came from the fallback after a malformed .amalit: %+v", dto.Resolved)
	}
}

func setNode4209(t *testing.T) (path string, created bool) {
	t.Helper()
	out, err := runChat(t, "chat", "config", "set", "--node", setNode, "--json", "--server", "http://127.0.0.1:1")
	if err != nil {
		t.Fatalf("set: %v", err)
	}
	var dto struct {
		Path    string `json:"path"`
		Created bool   `json:"created"`
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("json: %v (%s)", err, out)
	}
	return dto.Path, dto.Created
}

func exists4209(p string) bool { _, err := os.Stat(p); return err == nil }

// With no config.json anywhere, set creates .amalit/config.json in the working
// directory, and never a .hadron/ one.
func TestChatSetCreatesAmalitFolder4209(t *testing.T) {
	repo4209(t, nil)
	wd, _ := os.Getwd()
	path, created := setNode4209(t)
	if path != filepath.Join(wd, ".amalit", "config.json") || !created {
		t.Fatalf("path %s created %v", path, created)
	}
	if exists4209(filepath.Join(wd, ".hadron")) {
		t.Error("set created a .hadron/ folder")
	}
}

// A repo whose .hadron/ holds only a README (a Git-synced memory) gets
// .amalit/config.json; the README and the folder are left as they were.
func TestChatSetBesideAHadronReadme4209(t *testing.T) {
	root := repo4209(t, map[string]string{".hadron/README.md": "# memory root\n"})
	wd, _ := os.Getwd()
	path, created := setNode4209(t)
	if path != filepath.Join(wd, ".amalit", "config.json") || !created {
		t.Fatalf("path %s created %v", path, created)
	}
	if exists4209(filepath.Join(wd, ".hadron", "config.json")) || readFile(t, filepath.Join(root, ".hadron", "README.md")) != "# memory root\n" {
		t.Error("set touched the .hadron/ folder")
	}
}

// An existing .hadron/ repo keeps being written to .hadron/, and set never
// writes a second folder next to an existing config.json.
func TestChatSetEditsTheFileTheWalkFound4209(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"hadron only": {map[string]string{".hadron/config.json": cfg4209(nodeH4209)}, ".hadron"},
		"amalit only": {map[string]string{".amalit/config.json": cfg4209(nodeA4209)}, ".amalit"},
		"both":        {map[string]string{".amalit/config.json": cfg4209(nodeA4209), ".hadron/config.json": cfg4209(nodeH4209)}, ".amalit"},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo4209(t, tc.files)
			before := map[string]string{}
			for rel := range tc.files {
				before[rel] = readFile(t, filepath.Join(root, rel))
			}
			path, created := setNode4209(t)
			if path != filepath.Join(root, tc.want, "config.json") || created {
				t.Fatalf("path %s created %v, want %s", path, created, tc.want)
			}
			for _, folder := range []string{".amalit", ".hadron"} {
				_, had := tc.files[folder+"/config.json"]
				if !had && exists4209(filepath.Join(root, folder)) {
					t.Errorf("set made a second folder %s", folder)
				}
			}
			for rel, was := range before {
				if rel != tc.want+"/config.json" && readFile(t, filepath.Join(root, rel)) != was {
					t.Errorf("%s was changed", rel)
				}
			}
		})
	}
}

// With no config at all the human view names both files, each once.
func TestChatShowNoConfigNamesBothFolders4209(t *testing.T) {
	repo4209(t, nil)
	out, err := runChat(t, "chat", "config", "show", "--server", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no .amalit/config.json or .hadron/config.json") {
		t.Errorf("no-config line = %q", out)
	}
}

// An unreadable .hadron/config.json is never shadowed by a new .amalit/ one:
// set refuses and writes nothing.
func TestChatSetRefusesBesideUnreadableHadron4209(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads a chmod 000 file")
	}
	root := repo4209(t, map[string]string{".hadron/config.json": cfg4209(nodeH4209)})
	if err := os.Chmod(filepath.Join(root, ".hadron", "config.json"), 0); err != nil {
		t.Fatal(err)
	}
	_, err := runChat(t, "chat", "config", "set", "--node", setNode, "--server", "http://127.0.0.1:1")
	if err == nil {
		t.Fatal("set succeeded beside an unreadable .hadron/config.json")
	}
	if _, statErr := os.Stat(filepath.Join(root, "a", "b", ".amalit")); statErr == nil {
		t.Error("an .amalit/ folder was created")
	}
}

// asDir4209 makes config.json at rel a directory: it exists, cannot be read as a
// file, and behaves the same for root and non-root (chmod 000 does not).
func asDir4209(t *testing.T, root, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Chat half of the unreadable-file rule: a config file that exists but cannot be read is walked
// past, never used, and listed as skipped.
func TestChatUnreadableAmalitIsSkippedForHadron4209(t *testing.T) {
	root := repo4209(t, map[string]string{".hadron/config.json": cfg4209(nodeH4209)})
	asDir4209(t, root, ".amalit/config.json")
	out, err := runChat(t, "chat", "config", "show", "--json", "--server", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct {
		Config struct {
			Path    *string `json:"path"`
			Status  string  `json:"status"`
			Skipped []struct {
				Path string `json:"path"`
			} `json:"skipped"`
			AlsoPresent []string `json:"alsoPresent"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatal(err)
	}
	if dto.Config.Path == nil || *dto.Config.Path != filepath.Join(root, ".hadron", "config.json") || dto.Config.Status != "loaded" {
		t.Errorf("config = %+v", dto.Config)
	}
	if len(dto.Config.Skipped) != 1 || dto.Config.Skipped[0].Path != filepath.Join(root, ".amalit", "config.json") {
		t.Errorf("skipped = %+v", dto.Config.Skipped)
	}
	if len(dto.Config.AlsoPresent) != 0 {
		t.Errorf("a skipped file is not 'also present': %v", dto.Config.AlsoPresent)
	}
}

// An unreadable file behind the used one exists and is shadowed, so
// alsoPresent lists it.
func TestChatAlsoPresentListsUnreadableShadowedFile4209(t *testing.T) {
	root := repo4209(t, map[string]string{".amalit/config.json": cfg4209(nodeA4209)})
	asDir4209(t, root, ".hadron/config.json")
	dto := showChat4209(t)
	if len(dto.Config.AlsoPresent) != 1 || dto.Config.AlsoPresent[0] != filepath.Join(root, ".hadron", "config.json") {
		t.Errorf("alsoPresent = %v", dto.Config.AlsoPresent)
	}
}

// alsoPresent is reported when the used file is malformed, and `chat
// doctor` carries it in --json and in its text.
func TestChatAlsoPresentWithMalformedUsedFile4209(t *testing.T) {
	root := repo4209(t, map[string]string{
		".amalit/config.json": `{"chat": {`,
		".hadron/config.json": cfg4209(nodeH4209),
	})
	dto := showChat4209(t)
	if dto.Config.Status != "malformed" || len(dto.Config.AlsoPresent) != 1 || dto.Config.AlsoPresent[0] != filepath.Join(root, ".hadron", "config.json") {
		t.Errorf("config = %+v", dto.Config)
	}
}

func TestChatDoctorReportsAlsoPresent4209(t *testing.T) {
	root := repo4209(t, map[string]string{
		".amalit/config.json": cfg4209(nodeA4209),
		".hadron/config.json": cfg4209(nodeH4209),
	})
	gql, _ := captureGraphQL(t, map[string]string{"GetChannel": `{"data":{"channel":` + doctorChannelJSON + `}}`})
	other := filepath.Join(root, ".hadron", "config.json")
	out, err := runChat(t, "chat", "doctor", "--json", "--server", gql.URL)
	if err != nil {
		t.Fatalf("doctor: %v (%s)", err, out)
	}
	var dto struct {
		Config struct {
			AlsoPresent []string `json:"alsoPresent"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatal(err)
	}
	if len(dto.Config.AlsoPresent) != 1 || dto.Config.AlsoPresent[0] != other {
		t.Errorf("doctor alsoPresent = %v", dto.Config.AlsoPresent)
	}
	text, err := runChat(t, "chat", "doctor", "--server", gql.URL)
	if err != nil {
		t.Fatalf("doctor text: %v (%s)", err, text)
	}
	if !strings.Contains(text, other) || !strings.Contains(text, "not used") {
		t.Errorf("doctor text lacks the shadowed file: %q", text)
	}
}

// Every path the human view prints is a safe cell, the config path too.
func TestChatShowNeutralisesControlCharsInPaths4209(t *testing.T) {
	root := repo4209(t, nil)
	evil := filepath.Join(root, "a", "b", "\x1b[31mred")
	if err := os.MkdirAll(filepath.Join(evil, ".amalit"), 0o755); err != nil {
		t.Skipf("filesystem refuses the name: %v", err)
	}
	if err := os.WriteFile(filepath.Join(evil, ".amalit", "config.json"), []byte(cfg4209(nodeA4209)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(evil)
	out, err := runChat(t, "chat", "config", "show", "--server", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(out, 0x1b) {
		t.Errorf("an escape reached the terminal: %q", out)
	}
}

// `chat doctor`'s text neutralises control characters on every line that carries
// a path or a parse problem: the config line, the problem line, and the skipped
// line, with a malformed used file and with a skipped directory.
func TestChatDoctorNeutralisesControlCharsInPaths4209(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"malformed": {".amalit/config.json": `{"chat": {`},
		"skipped":   {".hadron/config.json": cfg4209(nodeH4209)},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo4209(t, nil)
			evil := filepath.Join(root, "a", "b", "\x1b[31mred")
			for rel, c := range files {
				if err := os.MkdirAll(filepath.Join(evil, filepath.Dir(rel)), 0o755); err != nil {
					t.Skipf("filesystem refuses the name: %v", err)
				}
				if err := os.WriteFile(filepath.Join(evil, rel), []byte(c), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if name == "skipped" {
				asDir4209(t, evil, ".amalit/config.json")
			}
			t.Chdir(evil)
			gql, _ := captureGraphQL(t, map[string]string{"GetChannel": `{"data":{"channel":` + doctorChannelJSON + `}}`})
			out, _ := runChat(t, "chat", "doctor", "--server", gql.URL)
			if !strings.Contains(out, "red") {
				t.Fatalf("doctor printed no path: %q", out)
			}
			if strings.ContainsRune(out, 0x1b) {
				t.Errorf("an escape reached the terminal: %q", out)
			}
		})
	}
}

// Values read from the config file (resolved coordinates, the inputs table and
// the legacy handle) are neutralised in the human view too.
func TestChatShowNeutralisesControlCharsInValues4209(t *testing.T) {
	repo4209(t, map[string]string{
		".amalit/config.json": `{"handle":"i\u001b[31mris","chat":{"memory":"hrn:mem:acme.com:t\u001b[31mc","messagesLoc":"chats:a\u001b[31mlpha:messages"}}`,
	})
	out, err := runChat(t, "chat", "config", "show", "--server", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "i [31mris") {
		t.Fatalf("handle line missing: %q", out)
	}
	for _, want := range []string{"hrn:mem:acme.com:t [31mc", "chats:a [31mlpha:messages"} {
		if !strings.Contains(out, want) {
			t.Errorf("neutralised value %q missing: %q", want, out)
		}
	}
	if strings.ContainsRune(out, 0x1b) {
		t.Errorf("an escape reached the terminal: %q", out)
	}
}

// An escape in a config value reaches the human views only through the inputs
// table and the resolved lines; both views neutralise it (cli#4381). The
// coordinates error itself never echoes file bytes, so the "unresolved" line is
// pinned by a direct writeShow test in internal/cmd/chat.
func TestChatShowAndDoctorNeutraliseAnUnresolvedConfigValue4381(t *testing.T) {
	repo4209(t, map[string]string{
		".amalit/config.json": `{"chat":{"node":"hrn:node:acme.com:t\u001b[31mc"}}`,
	})
	gql, _ := captureGraphQL(t, map[string]string{"GetChannel": `{"data":{"channel":` + doctorChannelJSON + `}}`})
	for name, args := range map[string][]string{
		"show":   {"chat", "config", "show", "--server", gql.URL},
		"doctor": {"chat", "doctor", "--server", gql.URL},
	} {
		t.Run(name, func(t *testing.T) {
			out, _ := runChat(t, args...)
			if !strings.Contains(out, "t [31mc") {
				t.Fatalf("the echoed value is not in the output (the test no longer reaches the line): %q", out)
			}
			if strings.ContainsRune(out, 0x1b) {
				t.Errorf("an escape reached the terminal: %q", out)
			}
		})
	}
}

// set edits the config found in a PARENT when run from a subdirectory, and
// creates nothing beside the working directory (cli#4381).
func TestChatSetEditsAnAncestorConfigFromASubdirectory4381(t *testing.T) {
	root := repo4209(t, map[string]string{".amalit/config.json": cfg4209(nodeA4209)})
	wd, _ := os.Getwd()
	if wd == root {
		t.Fatal("test must run below the repo root")
	}
	path, created := setNode4209(t)
	if path != filepath.Join(root, ".amalit", "config.json") || created {
		t.Fatalf("path %s created %v, want the ancestor's file, not created", path, created)
	}
	if exists4209(filepath.Join(wd, ".amalit")) || exists4209(filepath.Join(wd, ".hadron")) {
		t.Error("set created a folder in the working directory")
	}
}
