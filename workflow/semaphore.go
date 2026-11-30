package workflow

import (
	"time"

	"go.uber.org/cadence/internal"
)

// Semaphore is a named semaphore that workflow code acquires and releases. Use GetSemaphore to get one. Create the
// semaphore first with client.SemaphoreClient.
//
// Acquire(ctx) blocks until a token is granted. If no token is granted, it returns ErrSemaphoreTimeout when the
// acquire timeout passes (see WithAcquireTimeout), or ErrSemaphoreNotFound when the semaphore doesn't exist. A
// workflow holds or waits on at most one semaphore at a time, so Acquire returns an error if the workflow already
// holds or is waiting for any semaphore. It keeps waiting if ctx is cancelled.
//
// Release(ctx) releases the token. It does nothing if no token is held. A token that is never released is released
// when the workflow closes.
type Semaphore = internal.WorkflowSemaphore

var (
	// ErrSemaphoreTimeout is returned by Acquire when the acquire timeout passed before a token was granted.
	ErrSemaphoreTimeout = internal.ErrSemaphoreTimeout
	// ErrSemaphoreNotFound is returned by Acquire when the semaphore doesn't exist.
	ErrSemaphoreNotFound = internal.ErrSemaphoreNotFound
)

// GetSemaphore returns the semaphore with the given name. Calls with the same name return the same semaphore, so a
// token acquired through one call can be released through another.
//
// Example:
//
//	sem := workflow.GetSemaphore(ctx, "gpu-pool")
//	if err := sem.Acquire(workflow.WithAcquireTimeout(ctx, time.Minute)); err != nil {
//	    return err
//	}
//	defer sem.Release(ctx)
//	err := workflow.ExecuteActivity(ctx, callAPI).Get(ctx, nil)
func GetSemaphore(ctx Context, name string) Semaphore {
	return internal.GetSemaphore(ctx, name)
}

// WithAcquireTimeout bounds how long a later Acquire with this context waits for a token. Without it, the server's
// default applies.
func WithAcquireTimeout(ctx Context, d time.Duration) Context {
	return internal.WithAcquireTimeout(ctx, d)
}
