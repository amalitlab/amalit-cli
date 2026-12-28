package team

import "testing"

// cli#4584: a nameless worker's displayName is its URN, which is not a git ref.
func TestDefaultWorktreeBranch4584(t *testing.T) {
	for _, tc := range []struct {
		name, label, want string
		ok                bool
	}{
		{"Iris", "iris-2", "iris/iris-2", true},
		{"hrn:worker:acme.com:eng-team:agt-iris", "iris-2", "", false},
		{"", "iris-2", "", false},
		{"Mary Jane", "mj", "", false},
	} {
		got, ok := defaultWorktreeBranch(tc.name, tc.label)
		if got != tc.want || ok != tc.ok {
			t.Errorf("defaultWorktreeBranch(%q,%q) = %q,%v, want %q,%v", tc.name, tc.label, got, ok, tc.want, tc.ok)
		}
	}
}
