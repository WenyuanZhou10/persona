package node

import (
	"context"

	"github.com/nwverse/persona/server/internal/herdrcore"
)

// A prepared start exists only on Windows Herdr App launches. It is carried through
// creation, so terminal.run starts the program before any screen or readiness checks.
type herdrCoreProgramKey struct{}

type herdrCoreProgram struct {
	herdrcore.RunOpts
	expectedSessionID string
}

func herdrCoreProgramIn(ctx context.Context) *herdrCoreProgram {
	p, _ := ctx.Value(herdrCoreProgramKey{}).(*herdrCoreProgram)
	return p
}
