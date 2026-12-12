package orchestrator

import (
	"context"
	"strconv"
)

// SettingMaxParallel is the settings key of the parallel-run limit set in
// Settings; unset means the server config's maxParallelRuns applies.
const SettingMaxParallel = "max_parallel_runs"

// MaxParallelCap is the highest parallel-run limit Settings accepts.
const MaxParallelCap = 20

// ParallelLimit is the parallel-run limit: the server config's value and the
// one set in Settings.
type ParallelLimit struct {
	Default int // the server config's value
	Set     int // the value set in Settings; 0 when unset
}

// Effective is the limit that applies.
func (l ParallelLimit) Effective() int {
	if l.Set > 0 {
		return l.Set
	}
	return l.Default
}

// MaxParallel returns the parallel-run limit and where it comes from.
func (o *Orchestrator) MaxParallel(ctx context.Context) (ParallelLimit, error) {
	l := ParallelLimit{Default: o.cfg.MaxParallelRuns}
	v, found, err := o.st.Setting(ctx, SettingMaxParallel)
	if err != nil || !found {
		return l, err
	}
	if n, perr := strconv.Atoi(v); perr == nil && n > 0 {
		l.Set = n
	}
	return l, nil
}

// SetMaxParallel sets the parallel-run limit (1–MaxParallelCap), or clears
// it with 0 so the server config's value applies again. It takes effect at
// once: a raise starts waiting tickets, a cut stops no working run.
func (o *Orchestrator) SetMaxParallel(ctx context.Context, n int) error {
	var err error
	switch {
	case n == 0:
		err = o.st.DeleteSetting(ctx, SettingMaxParallel)
	case n >= 1 && n <= MaxParallelCap:
		err = o.st.SetSetting(ctx, SettingMaxParallel, strconv.Itoa(n))
	default:
		return invalid("maxParallelRuns must be 0 (the server default) to %d", MaxParallelCap)
	}
	if err != nil {
		return err
	}
	o.Kick()
	return nil
}

// parallelLimit is the limit the scheduler applies now. A store error falls
// back to the server config's value, so a failing read never stops the board.
func (o *Orchestrator) parallelLimit(ctx context.Context) int {
	l, err := o.MaxParallel(ctx)
	if err != nil {
		o.log.Error("read parallel-run limit", "err", err)
	}
	return l.Effective()
}
