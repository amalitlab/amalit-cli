package api

import "testing"

// CanonicalRequestUUID admits only the 36-character 8-4-4-4-12 hex form, so a
// storage-supplied signature-shaped id never prints (cli#3855, cli#3870).
// Upper-case hex is admitted as it is, and surrounding whitespace is trimmed
// before the check.
func TestCanonicalRequestUUID3870(t *testing.T) {
	const canon = "4f0e1c2a-8b3d-4a6e-9c1f-2d3e4f5a6b7c"
	cases := []struct {
		name, in, want string
	}{
		{"canonical", canon, canon},
		{"upper case", "4F0E1C2A-8B3D-4A6E-9C1F-2D3E4F5A6B7C", "4F0E1C2A-8B3D-4A6E-9C1F-2D3E4F5A6B7C"},
		{"surrounding space", "  " + canon + "\n", canon},
		{"36 characters, misplaced hyphens", "4f0e1c2a8-b3d-4a6e-9c1f-2d3e4f5a6b7c", ""},
		{"32 bare hex", "4f0e1c2a8b3d4a6e9c1f2d3e4f5a6b7c", ""},
		{"braces", "{" + canon + "}", ""},
		{"urn prefix", "urn:uuid:" + canon, ""},
		{"64 hex signature", "0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9", ""},
		{"trailing text", canon + "x", ""},
		{"non-hex", "4f0e1c2a-8b3d-4a6e-9c1f-2d3e4f5a6b7z", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		if got := CanonicalRequestUUID(c.in); got != c.want {
			t.Errorf("%s: CanonicalRequestUUID(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}
