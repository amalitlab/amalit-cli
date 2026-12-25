package team

import (
	"testing"
	"time"
)

// amalit-cli#4469: what --since takes and refuses.
func TestParseUseSince4469(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		in      string
		want    time.Time
		wantErr bool
	}{
		{"90m", now.Add(-90 * time.Minute), false},
		{"48h", now.Add(-48 * time.Hour), false},
		{"7d", now.Add(-7 * 24 * time.Hour), false},
		{"2026-12-01T00:00:00+01:00", time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC), false},
		{"-1d", time.Time{}, true},
		{"1.5d", time.Time{}, true},
		{"0d", time.Time{}, true},
		{"3651d", time.Time{}, true},
		{"yesterday", time.Time{}, true},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			got, err := parseUseSince(c.in, now)
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if !c.wantErr && !got.Equal(c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}
