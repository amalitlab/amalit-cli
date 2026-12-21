package coding

// cli#4209: the coding memory chain reads .amalit/config.json first and
// .hadron/config.json as the fallback, by the same per-level rule as chat.

import (
	"os"
	"path/filepath"
	"testing"
)

func write4209(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectCodingConfigAmalitFolder4209(t *testing.T) {
	const a, h = `{"memory":"hrn:mem:acme.com:new"}`, `{"memory":"hrn:mem:acme.com:old","coding":{"memory":"hrn:mem:acme.com:oldchecks"}}`
	deep := func(root string) string {
		d := filepath.Join(root, "x", "y")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	t.Run("amalit only", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".amalit/config.json", a)
		if got := projectCodingConfigFrom(deep(root)); got.Memory != "hrn:mem:acme.com:new" || got.Err != nil {
			t.Errorf("%+v", got)
		}
	})
	t.Run("hadron only is unchanged", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".hadron/config.json", h)
		if got := projectCodingConfigFrom(deep(root)); got.Memory != "hrn:mem:acme.com:old" || got.CodingMemory != "hrn:mem:acme.com:oldchecks" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("both at one level: .amalit wins whole-file", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".amalit/config.json", a)
		write4209(t, root, ".hadron/config.json", h)
		got := projectCodingConfigFrom(deep(root))
		if got.Memory != "hrn:mem:acme.com:new" || got.CodingMemory != "" {
			t.Errorf("a key merged from .hadron: %+v", got)
		}
	})
	t.Run("the nearest level wins", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".amalit/config.json", a)
		write4209(t, root, "x/.hadron/config.json", h)
		if got := projectCodingConfigFrom(deep(root)); got.Memory != "hrn:mem:acme.com:old" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("malformed .amalit does not fall through", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".amalit/config.json", "{not json")
		write4209(t, root, ".hadron/config.json", h)
		got := projectCodingConfigFrom(deep(root))
		if got.Err == nil || got.Memory != "" || filepath.Base(filepath.Dir(got.Path)) != ".amalit" {
			t.Errorf("%+v", got)
		}
	})
}
