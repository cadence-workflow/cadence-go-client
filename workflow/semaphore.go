package workflow

import (
	"go.uber.org/cadence/internal"
)

// SemaphoreOptions configures AcquireSemaphore. Set them on a context with WithSemaphoreOptions.
type SemaphoreOptions = internal.SemaphoreOptions

var (
	// ErrSemaphoreTimeout is returned by AcquireSemaphore when the acquire timeout passed before a token was granted.
	ErrSemaphoreTimeout = internal.ErrSemaphoreTimeout
	// ErrSemaphoreNotFound is returned by AcquireSemaphore when the semaphore doesn't exist.
	ErrSemaphoreNotFound = internal.ErrSemaphoreNotFound
)

// AcquireSemaphore waits for a token of the named semaphore and returns a function that releases it. Create the
// semaphore first with client.SemaphoreClient. Calling release again does nothing, and a token that is never released
// is released when the workflow closes.
//
// It returns ErrSemaphoreTimeout if no token is granted within the acquire timeout (see SemaphoreOptions), and
// ErrSemaphoreNotFound if the semaphore doesn't exist. A workflow holds or waits on one semaphore at a time, so it
// returns an error if the workflow already does. It also returns an error for an empty name or a negative timeout.
// Cancelling ctx doesn't stop the wait.
//
// Example:
//
//	ctx = workflow.WithSemaphoreOptions(ctx, workflow.SemaphoreOptions{AcquireTimeout: time.Minute})
//	release, err := workflow.AcquireSemaphore(ctx, "gpu-pool")
//	if err != nil {
//	    return err
//	}
//	defer release()
//	err = workflow.ExecuteActivity(ctx, callAPI).Get(ctx, nil)
func AcquireSemaphore(ctx Context, name string) (release func(), err error) {
	return internal.AcquireSemaphore(ctx, name)
}

// WithSemaphoreOptions makes a copy of the context with the options for a later AcquireSemaphore. Options already in
// the context are replaced as a whole.
func WithSemaphoreOptions(ctx Context, options SemaphoreOptions) Context {
	return internal.WithSemaphoreOptions(ctx, options)
}
