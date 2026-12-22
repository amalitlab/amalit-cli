package team

import "testing"

// cli#4357 (LOCAL P3, BLIND P3): the age label at every tier boundary.
func TestAgeSecondsLabelBoundaries4357(t *testing.T) {
	for sec, want := range map[int]string{
		0: "<1m", 59: "<1m", 60: "1m", 61: "1m", 119: "1m", 120: "2m", 3540: "59m", 3599: "59m",
		3600: "1h", 7199: "1h", 7200: "2h", 86399: "23h", 86400: "1d", 89999: "1d", 90000: "1d1h", 3*86400 + 4*3600: "3d4h", 7 * 86400: "7d",
	} {
		if got := ageSecondsLabel(sec); got != want {
			t.Errorf("ageSecondsLabel(%d) = %q, want %q", sec, got, want)
		}
	}
}
