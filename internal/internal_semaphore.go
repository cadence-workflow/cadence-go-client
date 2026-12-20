package internal

import (
	"errors"
	"math"
	"time"

	"go.uber.org/cadence/internal/common"
)

var (
	errSemaphoreNameNotSet      = errors.New("semaphore name is not set")
	errSemaphoreNegativeTimeout = errors.New("semaphore acquire timeout is negative")
	errSemaphoreAlreadyHeld     = errors.New("workflow already holds or is waiting for a semaphore")
)

const semaphoreOptionsContextKey contextKey = "semaphoreOptions"

type semaphoreAcquireInfo struct {
	acquireID string
}

func acquireSemaphore(ctx Context, name string) (func(), error) {
	if name == "" {
		return nil, errSemaphoreNameNotSet
	}
	options, _ := ctx.Value(semaphoreOptionsContextKey).(SemaphoreOptions)
	waitTimeoutSeconds, err := acquireWaitTimeoutSeconds(options.AcquireTimeout)
	if err != nil {
		return nil, err
	}

	env := getWorkflowEnvironment(ctx)
	future, settable := NewFuture(ctx)
	acquire := env.AcquireSemaphore(name, waitTimeoutSeconds, func(r []byte, e error) {
		settable.Set(nil, e)
	})
	if err := future.Get(ctx, nil); err != nil {
		return nil, err
	}
	// Calling release again does nothing: ReleaseSemaphore only releases an acquire that is still open.
	return func() {
		env.ReleaseSemaphore(acquire.acquireID)
	}, nil
}

// acquireWaitTimeoutSeconds rounds the timeout up to whole seconds. A timeout longer than the field can hold is
// sent as its largest value, since the server caps it at its own maximum anyway.
func acquireWaitTimeoutSeconds(timeout time.Duration) (int32, error) {
	if timeout < 0 {
		return 0, errSemaphoreNegativeTimeout
	}
	if timeout >= math.MaxInt32*time.Second {
		return math.MaxInt32, nil
	}
	return common.Int32Ceil(timeout.Seconds()), nil
}
