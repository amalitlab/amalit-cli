package team

import (
	"context"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// cli#4435: installing the check while another goroutine consults it must be
// race-free (run under -race).
func TestEndedBindingCheckInstallIsRaceFree4435(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			InstallEndedBindingCheck(&cmdutil.Factory{})
		}()
		go func() {
			defer wg.Done()
			noteEndedBinding(context.Background(), nil)
			suppressEndedBindingCheck()
		}()
	}
	wg.Wait()
}
