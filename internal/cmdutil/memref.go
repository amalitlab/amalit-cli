package cmdutil

import (
	"strings"

	urnlib "github.com/amalitlab/urn-lib-go"
)

const (
	memoryPrefixV1 = "ama:memory:"
	memoryPrefixV2 = "ama:mem:"
)

// MemoryPrefixV1 and MemoryPrefixV2 are the canonical-scheme prefixes of the v1
// (<org>::<slug>) and flat v2 memory URN, for callers outside this package that
// test or compose one.
const (
	MemoryPrefixV1 = memoryPrefixV1
	MemoryPrefixV2 = memoryPrefixV2
)

// stripMemoryPrefix removes an hrn:/urn: memory scheme prefix — v1 "memory" or
// the grammar-v2 "mem" type word — and reports whether one was present. urn:
// normalizes to hrn: first, so both legacy and canonical spellings are handled.
func stripMemoryPrefix(ref string) (body string, prefixed bool) {
	normalized := urnlib.NormalizeScheme(ref)
	for _, p := range []string{memoryPrefixV1, memoryPrefixV2} {
		if strings.HasPrefix(normalized, p) {
			return strings.TrimPrefix(normalized, p), true
		}
	}
	return ref, false
}

// MemoryParts decomposes a memory reference into its grammar-v2 (root, slug)
// atoms. It accepts every spelling the CLI advertises — a bare "org:slug" or
// "org::slug", or an hrn:memory:/urn:memory: (v1) / hrn:mem:/urn:mem: (v2) URN —
// and normalizes the separator either way. ok is false for a raw id (no
// separator), an unrelated scheme (hrn:node:…), or a malformed multi-part ref;
// callers pass those through for the server to resolve.
func MemoryParts(ref string) (root, slug string, ok bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", false
	}
	body, prefixed := stripMemoryPrefix(ref)
	if !prefixed && urnlib.HasSchemePrefix(ref) {
		return "", "", false // a non-memory URN (hrn:node:…): not ours to split
	}
	return pairAtoms(body)
}

// pairAtoms splits a two-atom URN body — <root><sep><slug>, the shape a memory
// and an App share — into its atoms. The sep is "::" (v1) or ":" (v2).
// Neither a root nor a slug atom may contain a colon, so a collapsed body must
// split into EXACTLY two atoms: this rejects "foo::bar::baz" and ":::". Shared
// by MemoryParts and AppParts so the two grammars cannot drift apart.
func pairAtoms(body string) (root, slug string, ok bool) {
	if strings.Contains(body, ":::") {
		return "", "", false
	}
	atoms := strings.Split(strings.ReplaceAll(body, "::", ":"), ":")
	if len(atoms) != 2 || atoms[0] == "" || atoms[1] == "" {
		return "", "", false
	}
	root, slug = atoms[0], atoms[1]
	if urnlib.ValidateAtomShape(root, root) != nil || urnlib.ValidateAtomShape(slug, slug) != nil {
		return "", "", false
	}
	return root, slug, true
}

// CanonicalMemoryRef normalizes a memory reference to the canonical grammar-v2
// flat URN hrn:mem:<root>:<slug> (#697 emission flip) for the server's
// memory(ref:) dispatch. A raw id (no separator) or an unrecognized shape passes
// through untouched — the server accepts every legacy spelling forever (#239),
// so the short forms the CLI advertises resolve consistently either way (#108).
func CanonicalMemoryRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if root, slug, ok := MemoryParts(ref); ok {
		if u, err := urnlib.ComposeUrnV2("mem", root, slug); err == nil {
			return u
		}
	}
	return ref // raw id or an unrecognized shape — let the server decide
}

// NodeURN composes the canonical grammar-v2 flat node URN
// hrn:node:<root>:<slug>:<loc…> for a (memory, loc). The memory's separators are
// normalized (single-colon and legacy "::" both accepted). It returns "" when
// the memory isn't an <org>::<slug> pair (a raw id, or a malformed multi-part
// ref) or loc is empty — composing a URN from those would produce an invalid one
// that resolves to nothing, silently defeating the existence probe (#129
// review). The caller must probe otherwise.
func NodeURN(memory, loc string) string {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return ""
	}
	root, slug, ok := MemoryParts(memory)
	if !ok {
		return ""
	}
	segments := append([]string{slug}, strings.Split(loc, ":")...)
	nodeURN, err := urnlib.ComposeUrnV2("node", root, segments...)
	if err != nil {
		return ""
	}
	return nodeURN
}

// platformSpecsMemories are the platform law corpus's memory URNs: the
// renamed root and the one a server that has not moved yet still emits. A
// check that names only one would silently stop applying against the other
// (the frame lint, #4193 review).
var platformSpecsMemories = []string{"ama:mem:us.amalit.ai:specs", "ama:mem:hadronmemory.com:specs"}

// IsPlatformSpecsMemory reports whether ref names the platform specs corpus,
// under either root.
func IsPlatformSpecsMemory(ref string) bool {
	canon := CanonicalMemoryRef(ref)
	for _, m := range platformSpecsMemories {
		if canon == m {
			return true
		}
	}
	return false
}
