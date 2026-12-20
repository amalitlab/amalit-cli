package skill

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/skilldoc"
)

// #4130 (blind review, part 7): a plugin directory or zip an earlier release
// wrote, as `hadron skill plugin`, is still this command's to replace; the
// rename must not turn "rebuild to the same --out" into a refusal.
func TestPluginWrittenByHadronIsStillReplaceable4130(t *testing.T) {
	host := skilldoc.HostClaudeSkill
	out := filepath.Join(home(t), "out")
	dir, zp := filepath.Join(out, "hadron"), filepath.Join(out, "hadron.zip")
	if r := writePluginArtifact(out, dir, zp, sample("v1")).r; r != nil {
		t.Fatal(r)
	}
	// Age both artifacts to what the earlier release wrote.
	write(t, filepath.Join(dir, pluginMarker), `{"producer":"hadron skill plugin","host":"`+host+`"}`)
	if err := os.Remove(zp); err != nil {
		t.Fatal(err)
	}
	zf, err := os.Create(zp)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeZip(zf, map[string][]byte{"x": []byte("old")}, legacyPluginProducer+" "+host); err != nil {
		t.Fatal(err)
	}
	_ = zf.Close()
	if zr, err := zip.OpenReader(zp); err != nil || zr.Comment != "hadron skill plugin "+host {
		t.Fatalf("setup: %v", err)
	}
	if r := checkReplaceable(dir, true, host); r != nil {
		t.Errorf("a directory written by hadron is refused: %+v", r)
	}
	if r := checkReplaceable(zp, false, host); r != nil {
		t.Errorf("a zip written by hadron is refused: %+v", r)
	}
	if r := writePluginArtifact(out, dir, zp, sample("v2")).r; r != nil {
		t.Fatalf("rebuild over a hadron artifact: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "skills", "a", "SKILL.md")); string(b) != "v2" {
		t.Errorf("the artifact was not replaced: %q", b)
	}
}

// The update recipe in --help names one marketplace throughout: the plugin's
// own name, which is the default plugin name (review part 7: one line said
// amalit while the other three said hadron).
func TestPluginHelpRecipeNamesOneMarketplace4130(t *testing.T) {
	long := newCmdPlugin(nil).Long
	for _, want := range []string{
		"claude plugin install " + defaultPluginName + "@" + defaultPluginName,
		"claude plugin marketplace update " + defaultPluginName + "\n",
		"claude plugin update " + defaultPluginName + "@" + defaultPluginName,
	} {
		if !strings.Contains(long, want) {
			t.Errorf("the plugin help lacks %q", want)
		}
	}
}

// #4143 item 5 (QA F1, security F2): only amalit's and hadron's own markers make
// an artifact this command's to replace. One naming another producer, or the
// same producer for another host, is left alone, so the legacy producer cannot
// have loosened the check into accepting anything.
func TestPluginWrittenByAnotherProducerIsRefused4143(t *testing.T) {
	host := skilldoc.HostClaudeSkill
	out := filepath.Join(home(t), "out")
	dir, zp := filepath.Join(out, "plugin"), filepath.Join(out, "plugin.zip")
	if r := writePluginArtifact(out, dir, zp, sample("v1")).r; r != nil {
		t.Fatal(r)
	}
	for _, producer := range []string{"some other tool", "hadron skill plugin2", "amalit", ""} {
		write(t, filepath.Join(dir, pluginMarker), `{"producer":"`+producer+`","host":"`+host+`"}`)
		if r := checkReplaceable(dir, true, host); r == nil || r.Code != reasonArtifactNotOurs {
			t.Errorf("a directory marked by %q is replaceable: %+v", producer, r)
		}
	}
	write(t, filepath.Join(dir, pluginMarker), `{"producer":"hadron skill plugin","host":"another-host"}`)
	if r := checkReplaceable(dir, true, host); r == nil || r.Code != reasonArtifactNotOurs {
		t.Errorf("a hadron marker for another host is replaceable: %+v", r)
	}
	for _, comment := range []string{"some other tool " + host, "hadron skill plugin " + host + "x", "hadron skill plugin"} {
		if err := os.Remove(zp); err != nil {
			t.Fatal(err)
		}
		zf, err := os.Create(zp)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeZip(zf, map[string][]byte{"x": []byte("old")}, comment); err != nil {
			t.Fatal(err)
		}
		_ = zf.Close()
		if r := checkReplaceable(zp, false, host); r == nil || r.Code != reasonArtifactNotOurs {
			t.Errorf("a zip commented %q is replaceable: %+v", comment, r)
		}
	}
}
