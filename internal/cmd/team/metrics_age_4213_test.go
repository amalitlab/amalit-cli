package team

import "testing"

// hadron-cli#4213: metricsAge spells the server's ageSeconds, minutes included
// at every size, hours and days only when they are not zero. The boundaries.
func TestMetricsAgeBoundaries4213(t *testing.T) {
	for seconds, want := range map[int]string{
		0:      "0s",
		1:      "1s",
		59:     "59s",
		60:     "1m",
		61:     "1m",
		3599:   "59m",
		3600:   "1h",
		3660:   "1h 1m",
		86399:  "23h 59m",
		86400:  "1d",
		90000:  "1d 1h",
		93784:  "1d 2h 3m",
		172800: "2d",
		-5:     "-5s",
	} {
		if got := metricsAge(seconds); got != want {
			t.Errorf("metricsAge(%d) = %q, want %q", seconds, got, want)
		}
	}
}
