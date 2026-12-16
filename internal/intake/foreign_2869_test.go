package intake

import (
	"context"
	"errors"
	"testing"
)

func TestWriteNotMineIsExplicitAndExitZeroOnly2869(t *testing.T) {
	for _, call := range []string{"mark-tracked", "untrack", "report"} {
		for _, tc := range []struct{ name, answer, tail, want string }{
			{"legacy", "{}", "", "success"},
			{"false", "{\"notMine\":false}", "", "success"},
			{"foreign", "{\"notMine\":true}", "", "foreign"},
			{"null", "{\"notMine\":null}", "", "output"},
			{"string", "{\"notMine\":\"true\"}", "", "output"},
			{"number", "{\"notMine\":1}", "", "output"},
			{"nonzero cannot skip", "{\"notMine\":true}", "; exit 2", "refused"},
			{"malformed", "{\"notMine\":true}junk", "", "output"},
		} {
			t.Run(call+"/"+tc.name, func(t *testing.T) {
				r := adapter(t, `cat >/dev/null; printf '%s' '`+tc.answer+`'`+tc.tail)
				var err error
				switch call {
				case "mark-tracked":
					err = r.MarkTracked(context.Background(), "opaque", Task{ID: "t"}, Worker{ID: "w"})
				case "untrack":
					err = r.Untrack(context.Background(), "opaque")
				case "report":
					err = r.Report(context.Background(), "opaque", Task{ID: "t"}, "CANCELLED")
				}
				var foreign *NotMineError
				var refused *RefusedError
				var output *OutputError
				ok := false
				switch tc.want {
				case "success":
					ok = err == nil
				case "foreign":
					ok = errors.As(err, &foreign) && foreign.Call == call
				case "refused":
					ok = errors.As(err, &refused)
				case "output":
					ok = errors.As(err, &output)
				}
				if !ok {
					t.Fatalf("want %s, got %T %v", tc.want, err, err)
				}
			})
		}
	}
}
