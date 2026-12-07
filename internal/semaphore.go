package internal

import (
	"errors"
	"time"
)

// CreateSemaphoreRequest is the request to SemaphoreClient.Create.
type CreateSemaphoreRequest struct {
	// SemaphoreName is unique within the domain. Required.
	SemaphoreName string
	// Capacity is the total number of tokens. Required, must be positive.
	Capacity int32
}

// Semaphore holds a semaphore's settings, as returned by SemaphoreClient.
type Semaphore struct {
	SemaphoreName string
	Capacity      int32
}

var (
	// ErrSemaphoreTimeout is returned by AcquireSemaphore when the acquire timeout passed before a token was granted.
	ErrSemaphoreTimeout = errors.New("semaphore acquire timed out")
	// ErrSemaphoreNotFound is returned by AcquireSemaphore when the semaphore doesn't exist.
	ErrSemaphoreNotFound = errors.New("semaphore not found")
)

type SemaphoreOptions struct {
	// AcquireTimeout bounds how long AcquireSemaphore waits for a token. Optional, the server's default applies
	// when it is 0.
	AcquireTimeout time.Duration
}

func AcquireSemaphore(ctx Context, name string) (release func(), err error) {
	return acquireSemaphore(ctx, name)
}

func WithSemaphoreOptions(ctx Context, options SemaphoreOptions) Context {
	return WithValue(ctx, semaphoreOptionsContextKey, options)
}
