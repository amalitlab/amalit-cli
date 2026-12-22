package team

import (
	"strconv"
	"testing"
)

// hadron-cli#4213: metricsAge spells the server's ageSeconds as days, hours and
// minutes, each only when it is not zero; seconds below a minute stay seconds and
// the leftover seconds of a longer age are dropped. The boundaries.
func TestMetricsAgeBoundaries4213(t *testing.T) {
	for _, c := range []struct {
		seconds int
		want    string
	}{
		{0, "0s"}, {1, "1s"}, {59, "59s"}, {60, "1m"}, {61, "1m"}, {119, "1m"}, {3599, "59m"}, {3600, "1h"}, {3660, "1h 1m"},
		{86399, "23h 59m"}, {86400, "1d"}, {86460, "1d 1m"}, {90000, "1d 1h"}, {93784, "1d 2h 3m"}, {172800, "2d"}, {-5, "-5s"},
	} {
		t.Run(strconv.Itoa(c.seconds), func(t *testing.T) {
			if got := metricsAge(c.seconds); got != c.want {
				t.Errorf("metricsAge(%d) = %q, want %q", c.seconds, got, c.want)
			}
		})
	}
}
