//go:build windows

package team

import (
	"context"
	"errors"
)

// clearSupported: no clear path on Windows (ruling R10); a reset there ends as before.
const clearSupported = false

func spawnClearHelper(context.Context, clearRequest) (int, error) {
	return 0, errors.New("the clear-based reset is not built for Windows")
}

// No liveness on Windows (no clear path): every helper reads unknown, so the age rule stands.
func pidAlive(int) bool                  { return false }
func procStartToken(int) (string, error) { return "", errors.New("not built for Windows") }
