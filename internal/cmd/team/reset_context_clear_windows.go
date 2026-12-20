//go:build windows

package team

import (
	"context"
	"errors"
)

// clearSupported: no clear path on Windows (ruling R10); a reset there ends as before.
const clearSupported = false

func spawnClearHelper(context.Context, clearRequest) error {
	return errors.New("the clear-based reset is not built for Windows")
}
