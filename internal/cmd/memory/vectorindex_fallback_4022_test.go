package memory

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/api/gen"
)

// hadron-cli#4022: the older-server read (GetMemoryDetailNoVectorIndex) is a second
// copy of GetMemoryDetail's selection, carried into the newer response type by a JSON
// round trip. Nothing else ties the two together, so a field added to one document
// alone would read empty on an older server without a test failing. The two documents
// must select the same fields apart from vectorIndex and their own name.
func TestMemoryDetailFallbackSelectsTheSameFields4022(t *testing.T) {
	selection := func(doc string) string {
		doc = regexp.MustCompile(`(?s)vectorIndex\s*\{.*?\}`).ReplaceAllString(doc, "")
		doc = regexp.MustCompile(`query\s+\w+`).ReplaceAllString(doc, "query Q")
		return strings.Join(strings.Fields(doc), " ")
	}
	full, legacy := selection(gen.GetMemoryDetail_Operation), selection(gen.GetMemoryDetailNoVectorIndex_Operation)
	if full != legacy {
		t.Errorf("GetMemoryDetail and GetMemoryDetailNoVectorIndex select different fields:\n full:   %s\n legacy: %s", full, legacy)
	}
	selectsIndex := regexp.MustCompile(`vectorIndex\s*\{`)
	if selectsIndex.MatchString(gen.GetMemoryDetailNoVectorIndex_Operation) || !selectsIndex.MatchString(gen.GetMemoryDetail_Operation) {
		t.Errorf("only GetMemoryDetail selects vectorIndex")
	}
}
