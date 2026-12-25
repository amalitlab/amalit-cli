package team

import (
	"reflect"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
)

func p4461[T any](v T) *T { return &v }

// termsNotApplied names the terms this call sent that the returned grant does not carry (amalit-cli#4461).
func TestTermsNotApplied4461(t *testing.T) {
	cases := []struct {
		name string
		sent gen.CreateGrantInput
		got  workerGrantDTO
		want []string
	}{
		{"nothing sent but a reason, same reason", gen.CreateGrantInput{Reason: "r"}, workerGrantDTO{Reason: "r"}, nil},
		{"reason differs", gen.CreateGrantInput{Reason: "new"}, workerGrantDTO{Reason: "old"}, []string{"reason"}},
		{"whitespace around the reason is not a difference", gen.CreateGrantInput{Reason: " r "}, workerGrantDTO{Reason: "r"}, nil},
		{"expiry sent, returned null", gen.CreateGrantInput{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00Z")}, workerGrantDTO{Reason: "r"}, []string{"expiry"}},
		{"start sent, returned null", gen.CreateGrantInput{Reason: "r", StartsAt: p4461("2026-12-31T00:00:00Z")}, workerGrantDTO{Reason: "r"}, []string{"start"}},
		{"expiry omitted, returned has one (a server default)", gen.CreateGrantInput{Reason: "r"}, workerGrantDTO{Reason: "r", ExpiresAt: p4461("2027-01-01T00:00:00Z")}, nil},
		{"expiry: the same instant in another offset", gen.CreateGrantInput{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00Z")}, workerGrantDTO{Reason: "r", ExpiresAt: p4461("2026-12-31T01:00:00+01:00")}, nil},
		{"expiry: a different instant", gen.CreateGrantInput{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00Z")}, workerGrantDTO{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:01Z")}, []string{"expiry"}},
		// The server stores a timestamp to the millisecond, so a finer one sent comes back truncated: the same instant.
		{"expiry: sub-millisecond precision sent, stored to the millisecond", gen.CreateGrantInput{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00.123456Z")}, workerGrantDTO{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00.123Z")}, nil},
		// The server turns the sent text into a JavaScript Date and stores toISOString(), which truncates extra fractional digits
		// (checked: .9996 becomes .999, not 1.000), so truncation here is the same operation, not a guess.
		{"expiry: .9996 is stored as .999, not rounded up", gen.CreateGrantInput{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00.9996Z")}, workerGrantDTO{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00.999Z")}, nil},
		{"expiry: a full millisecond apart is a difference", gen.CreateGrantInput{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00.124Z")}, workerGrantDTO{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00.123Z")}, []string{"expiry"}},
		{"a sent date this CLI cannot parse is not judged", gen.CreateGrantInput{Reason: "r", ExpiresAt: p4461("tomorrow")}, workerGrantDTO{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00Z")}, nil},
		{"a returned date this CLI cannot parse is not judged", gen.CreateGrantInput{Reason: "r", ExpiresAt: p4461("2026-12-31T00:00:00Z")}, workerGrantDTO{Reason: "r", ExpiresAt: p4461("soon")}, nil},
		{"count sent, returned null", gen.CreateGrantInput{Reason: "r", MaxUses: p4461(3)}, workerGrantDTO{Reason: "r"}, []string{"count"}},
		{"count differs", gen.CreateGrantInput{Reason: "r", MaxUses: p4461(3)}, workerGrantDTO{Reason: "r", MaxUses: p4461(5)}, []string{"count"}},
		{"count equal", gen.CreateGrantInput{Reason: "r", MaxUses: p4461(3)}, workerGrantDTO{Reason: "r", MaxUses: p4461(3)}, nil},
		{"count omitted, returned has one", gen.CreateGrantInput{Reason: "r"}, workerGrantDTO{Reason: "r", MaxUses: p4461(9)}, nil},
		{"several, in a fixed order", gen.CreateGrantInput{Reason: "new", StartsAt: p4461("2026-12-30T00:00:00Z"), ExpiresAt: p4461("2026-12-31T00:00:00Z"), MaxUses: p4461(1)},
			workerGrantDTO{Reason: "old", MaxUses: p4461(2)}, []string{"start", "expiry", "count", "reason"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := termsNotApplied(c.sent, c.got); !reflect.DeepEqual(got, c.want) {
				t.Errorf("termsNotApplied = %v, want %v", got, c.want)
			}
		})
	}
}
