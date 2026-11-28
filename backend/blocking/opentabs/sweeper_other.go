//go:build !windows

package opentabs

// Sweeper is a no-op off Windows (enforcement is Windows-only).
type Sweeper struct{}

// NewSweeper returns a no-op Sweeper.
func NewSweeper(func(string)) *Sweeper { return &Sweeper{} }

// Check does nothing off Windows.
func (*Sweeper) Check([]string) {}
