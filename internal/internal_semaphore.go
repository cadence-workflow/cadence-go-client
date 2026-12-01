package internal

import (
	"errors"
	"time"

	"go.uber.org/cadence/internal/common"
)

var (
	errSemaphoreNameNotSet      = errors.New("semaphore name is not set")
	errSemaphoreNegativeTimeout = errors.New("semaphore acquire timeout is negative")
	errSemaphoreAlreadyHeld     = errors.New("workflow already holds or is waiting for a semaphore")
)

const semaphoreAcquireTimeoutContextKey contextKey = "semaphoreAcquireTimeout"

type (
	semaphoreImpl struct {
		name    string
		acquire *semaphoreAcquireInfo // nil when no token is held
	}

	semaphoreAcquireInfo struct {
		acquireID string
	}
)

func (s *semaphoreImpl) Acquire(ctx Context) error {
	if s.name == "" {
		return errSemaphoreNameNotSet
	}
	timeout, _ := ctx.Value(semaphoreAcquireTimeoutContextKey).(time.Duration)
	waitTimeoutSeconds := common.Int32Ceil(timeout.Seconds())
	if waitTimeoutSeconds < 0 {
		return errSemaphoreNegativeTimeout
	}

	future, settable := NewFuture(ctx)
	acquire := getWorkflowEnvironment(ctx).AcquireSemaphore(s.name, waitTimeoutSeconds, func(r []byte, e error) {
		settable.Set(nil, e)
	})
	if err := future.Get(ctx, nil); err != nil {
		return err
	}
	s.acquire = acquire
	return nil
}

func (s *semaphoreImpl) Release(ctx Context) {
	if s.acquire == nil {
		return
	}
	getWorkflowEnvironment(ctx).ReleaseSemaphore(s.acquire.acquireID)
	s.acquire = nil
}
