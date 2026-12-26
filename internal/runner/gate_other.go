//go:build !darwin

package runner

import (
	"context"
	"os"
)

func (g *launchGate) authorize(ctx context.Context, _ *os.Process) error {
	return g.sendRelease(ctx)
}
