// Copyright (c) 2017 Uber Technologies, Inc.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package cadence

import (
	"time"

	"go.uber.org/cadence/.gen/go/shared"
	"go.uber.org/cadence/internal"
	"go.uber.org/cadence/workflow"
)

type (
	// CustomError returned from workflow and activity implementations with reason and optional details.
	CustomError = internal.CustomError

	CustomErrorOption = internal.CustomErrorOption

	// CanceledError returned when operation was canceled.
	CanceledError = internal.CanceledError

	// NonDeterministicError is returned when a workflow's replay was non-deterministic, and it could not be resumed safely.
	NonDeterministicError = internal.NonDeterministicError
)

// ErrNoData is returned when trying to extract strong typed data while there is no data available.
var ErrNoData = internal.ErrNoData

// NewCustomError create new instance of *CustomError with reason and optional details.
// Use CustomError for any use case specific errors that cross activity and child workflow boundaries.
func NewCustomError(reason string, details ...interface{}) *CustomError {
	return internal.NewCustomError(reason, details...)
}

// WithFailureCategory sets the failure category on a CustomError. The FailureCategory can influence retry and logging
// behavior independently of the RetryPolicy. By default, the FailureCategory is shared.FailureCategoryStandard.
// The result of this function should be passed to NewCustomError in order to include it.
// This is currently only supported for Activity results
func WithFailureCategory(failureCategory shared.FailureCategory) CustomErrorOption {
	return internal.WithFailureCategory(failureCategory)
}

// WithNextRetryDelay overrides the delay until the next attempt of the activity returning this error. This does not
// influence whether the activity itself will be retried, which is still determined by the RetryPolicy and FailureCategory.
// The result of this function should be passed to NewCustomError in order to include it.
func WithNextRetryDelay(delay time.Duration) CustomErrorOption {
	return internal.WithNextRetryDelay(delay)
}

// NewCanceledError creates a CanceledError instance.
// Return this error from an activity or child workflow to indicate that it was successfully cancelled.
//
// Only return this error (or ctx.Err()) from an activity if the activity's context was cancelled by its workflow.
// Returning it without the workflow requesting cancellation will be rejected by the server; the activity will then
// time out, and the timeout is retried if the retry policy allows it.
//
// To stop an activity without retries when no cancellation was requested, return NewCustomError with a reason
// listed in NonRetriableErrorReasons.
func NewCanceledError(details ...interface{}) *CanceledError {
	return internal.NewCanceledError(details...)
}

// IsCustomError return if the err is a CustomError
func IsCustomError(err error) bool {
	_, ok := err.(*CustomError)
	return ok
}

// IsWorkflowExecutionAlreadyStartedError return if the err is a WorkflowExecutionAlreadyStartedError
func IsWorkflowExecutionAlreadyStartedError(err error) bool {
	_, ok := err.(*shared.WorkflowExecutionAlreadyStartedError)
	return ok
}

// IsCanceledError return if the err is a CanceledError
func IsCanceledError(err error) bool {
	_, ok := err.(*CanceledError)
	return ok
}

// IsGenericError return if the err is a GenericError
func IsGenericError(err error) bool {
	_, ok := err.(*workflow.GenericError)
	return ok
}

// IsTimeoutError return if the err is a TimeoutError
func IsTimeoutError(err error) bool {
	_, ok := err.(*workflow.TimeoutError)
	return ok
}

// IsTerminatedError return if the err is a TerminatedError
func IsTerminatedError(err error) bool {
	_, ok := err.(*workflow.TerminatedError)
	return ok
}

// IsPanicError return if the err is a PanicError
func IsPanicError(err error) bool {
	_, ok := err.(*workflow.PanicError)
	return ok
}
