package internal

import (
	"errors"
	"time"
)

// CreateSemaphoreRequest is the request to SemaphoreClient.Create.
type CreateSemaphoreRequest struct {
	// SemaphoreName is unique within the domain. Required.
	SemaphoreName string
	// Capacity is the total number of tokens. Each successful Acquire holds one token until it is released, so at
	// most Capacity acquires hold the semaphore at once. Required, must be positive.
	Capacity int32
	// BucketCapacity is the number of tokens in each bucket. The server splits the tokens into buckets and serves
	// each bucket from one host. Optional, the server picks a default when it is 0.
	BucketCapacity int32
}

// Semaphore holds a semaphore's settings, as returned by SemaphoreClient.
type Semaphore struct {
	SemaphoreName  string
	Capacity       int32
	BucketCapacity int32
}

var (
	// ErrSemaphoreTimeout is returned by Acquire when the acquire timeout passed before a token was granted.
	ErrSemaphoreTimeout = errors.New("semaphore acquire timed out")
	// ErrSemaphoreNotFound is returned by Acquire when the semaphore doesn't exist.
	ErrSemaphoreNotFound = errors.New("semaphore not found")
)

// WorkflowSemaphore is a named semaphore that workflow code acquires and releases. Use GetSemaphore to get one.
type WorkflowSemaphore interface {
	// Acquire blocks until a token is granted.
	//
	// A workflow holds or waits on at most one semaphore at a time: Acquire returns an error if the workflow
	// already holds or is waiting for any semaphore. It also returns an error if the name is empty or the
	// acquire timeout is negative.
	//
	// If no token is granted, it returns ErrSemaphoreTimeout when the acquire timeout passes, or
	// ErrSemaphoreNotFound when the semaphore doesn't exist. It keeps waiting if ctx is cancelled.
	Acquire(ctx Context) error

	// Release releases the token. It does nothing if no token is held. A token that is never released is
	// released when the workflow closes.
	Release(ctx Context)
}

// GetSemaphore returns the semaphore with the given name. Calls with the same name return the same semaphore,
// so a token acquired through one call can be released through another.
func GetSemaphore(ctx Context, name string) WorkflowSemaphore {
	return getWorkflowEnvOptions(ctx).getSemaphore(name)
}

// WithAcquireTimeout bounds how long a later Acquire with this context waits for a token. Without it, the
// server's default applies.
func WithAcquireTimeout(ctx Context, d time.Duration) Context {
	return WithValue(ctx, semaphoreAcquireTimeoutContextKey, d)
}
