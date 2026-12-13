//go:build !darwin

package debugtrace

import (
	"context"
	"errors"
)

// readHost has no implementation here yet; the report then covers the guest
// alone.
func readHost(context.Context, int) (hostReading, error) {
	return hostReading{}, errors.New("host sampling needs macOS")
}
