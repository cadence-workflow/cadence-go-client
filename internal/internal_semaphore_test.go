package internal

import (
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.uber.org/cadence/.gen/go/shared"
	"go.uber.org/cadence/internal/common"
)

const semaphoreTestWorkflowName = "semaphoreTestWorkflow"

func semaphoreTestWorkflow(ctx Context) (string, error) {
	release, err := AcquireSemaphore(ctx, "test-semaphore")
	if errors.Is(err, ErrSemaphoreTimeout) {
		release, err = AcquireSemaphore(ctx, "test-semaphore")
	}
	if errors.Is(err, ErrSemaphoreNotFound) {
		return "not found", nil
	}
	if err != nil {
		return "", err
	}
	release()
	// The replayer compares only the result of the last decision task, so the timer keeps the release out of it.
	if err := Sleep(ctx, time.Second); err != nil {
		return "", err
	}
	return "released", nil
}

// semaphoreExtraCallsTestWorkflow makes the same decisions as semaphoreTestWorkflow when the acquire is granted, plus
// calls that send no decision.
func semaphoreExtraCallsTestWorkflow(ctx Context) (string, error) {
	release, err := AcquireSemaphore(ctx, "test-semaphore")
	if err != nil {
		return "", err
	}
	if _, err := AcquireSemaphore(ctx, "test-semaphore"); !errors.Is(err, errSemaphoreAlreadyHeld) {
		return "", fmt.Errorf("second acquire returned %v", err)
	}
	release()
	release()
	if err := Sleep(ctx, time.Second); err != nil {
		return "", err
	}
	return "released", nil
}

func TestReplaySemaphoreWorkflow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		workflow func(ctx Context) (string, error)
		history  *shared.History
	}{
		{
			name:     "acquired and released",
			workflow: semaphoreTestWorkflow,
			history:  getTestSemaphoreAcquiredAndReleasedHistory(t),
		},
		{
			name:     "timed out, then acquired on retry",
			workflow: semaphoreTestWorkflow,
			history:  getTestSemaphoreTimedOutThenAcquiredHistory(t),
		},
		{
			name:     "semaphore not found",
			workflow: semaphoreTestWorkflow,
			history:  getTestSemaphoreNotFoundHistory(t),
		},
		{
			name:     "token lost and acquired again",
			workflow: semaphoreTestWorkflow,
			history:  getTestSemaphoreTokenLostHistory(t),
		},
		{
			name:     "token lost, then the semaphore is not found: release sends no decision",
			workflow: semaphoreTestWorkflow,
			history:  getTestSemaphoreTokenLostThenNotFoundHistory(t),
		},
		{
			name:     "acquire while holding and second release send no decision",
			workflow: semaphoreExtraCallsTestWorkflow,
			history:  getTestSemaphoreAcquiredAndReleasedHistory(t),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replayer := NewWorkflowReplayer()
			replayer.RegisterWorkflowWithOptions(tc.workflow, RegisterWorkflowOptions{Name: semaphoreTestWorkflowName})

			err := replayer.ReplayWorkflowHistory(getTestLogger(t), tc.history)
			assert.NoError(t, err)
		})
	}
}

func TestAcquireWaitTimeoutSeconds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		want    int32
		wantErr error
	}{
		{name: "rounded up to whole seconds", timeout: 1500 * time.Millisecond, want: 2},
		{name: "capped at MaxInt32 seconds", timeout: 100 * 365 * 24 * time.Hour, want: math.MaxInt32},
		{name: "negative is refused", timeout: -500 * time.Millisecond, wantErr: errSemaphoreNegativeTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := acquireWaitTimeoutSeconds(tc.timeout)

			assert.Equal(t, tc.wantErr, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestSemaphoreInTestEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name    string
		run     func(ctx Context) error
		wantErr error
	}{
		{
			name: "acquire again after a release",
			run: func(ctx Context) error {
				release, err := AcquireSemaphore(ctx, "test-semaphore")
				if err != nil {
					return err
				}
				release()
				_, err = AcquireSemaphore(ctx, "test-semaphore")
				return err
			},
		},
		{
			name: "acquire with an empty semaphore name",
			run: func(ctx Context) error {
				_, err := AcquireSemaphore(ctx, "")
				return err
			},
			wantErr: errSemaphoreNameNotSet,
		},
		{
			name: "acquire with a negative acquire wait timeout",
			run: func(ctx Context) error {
				ctx = WithSemaphoreOptions(ctx, SemaphoreOptions{AcquireTimeout: -time.Second})
				_, err := AcquireSemaphore(ctx, "test-semaphore")
				return err
			},
			wantErr: errSemaphoreNegativeTimeout,
		},
		{
			name: "acquire while holding another semaphore",
			run: func(ctx Context) error {
				if _, err := AcquireSemaphore(ctx, "test-semaphore"); err != nil {
					return err
				}
				_, err := AcquireSemaphore(ctx, "other-semaphore")
				return err
			},
			wantErr: errSemaphoreAlreadyHeld,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestWorkflowEnv(t)
			var err error
			env.ExecuteWorkflow(func(ctx Context) error {
				err = tc.run(ctx)
				return nil
			})
			require.NoError(t, env.GetWorkflowError())
			assert.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func getTestSemaphoreAcquiredAndReleasedHistory(t *testing.T) *shared.History {
	return &shared.History{
		Events: []*shared.HistoryEvent{
			createTestEventWorkflowExecutionStarted(1, &shared.WorkflowExecutionStartedEventAttributes{
				WorkflowType: &shared.WorkflowType{Name: common.StringPtr(semaphoreTestWorkflowName)},
				TaskList:     testTaskList,
				Input:        testEncodeFunctionArgs(t, getDefaultDataConverter()),
			}),
			createTestEventDecisionTaskScheduled(2, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(3),
			createTestEventDecisionTaskCompleted(4, &shared.DecisionTaskCompletedEventAttributes{}),
			createTestEventSemaphoreAcquireInitiated(5, "test-semaphore", "0"),
			createTestEventSemaphoreAcquired(6, 5),
			createTestEventDecisionTaskScheduled(7, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(8),
			createTestEventDecisionTaskCompleted(9, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(7),
				StartedEventId:   common.Int64Ptr(8),
			}),
			createTestEventSemaphoreReleased(10, 5),
			createTestEventTimerStarted(11, 2),
			createTestEventTimerFired(12, 2),
			createTestEventDecisionTaskScheduled(13, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(14),
			createTestEventDecisionTaskCompleted(15, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(13),
				StartedEventId:   common.Int64Ptr(14),
			}),
			createTestEventWorkflowExecutionCompleted(16, &shared.WorkflowExecutionCompletedEventAttributes{
				Result:                       testEncodeFunctionArgs(t, getDefaultDataConverter(), "released"),
				DecisionTaskCompletedEventId: common.Int64Ptr(15),
			}),
		},
	}
}

func getTestSemaphoreTimedOutThenAcquiredHistory(t *testing.T) *shared.History {
	return &shared.History{
		Events: []*shared.HistoryEvent{
			createTestEventWorkflowExecutionStarted(1, &shared.WorkflowExecutionStartedEventAttributes{
				WorkflowType: &shared.WorkflowType{Name: common.StringPtr(semaphoreTestWorkflowName)},
				TaskList:     testTaskList,
				Input:        testEncodeFunctionArgs(t, getDefaultDataConverter()),
			}),
			createTestEventDecisionTaskScheduled(2, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(3),
			createTestEventDecisionTaskCompleted(4, &shared.DecisionTaskCompletedEventAttributes{}),
			createTestEventSemaphoreAcquireInitiated(5, "test-semaphore", "0"),
			createTestEventSemaphoreAcquireFailed(6, 5, shared.SemaphoreAcquireFailedCauseTimedOut),
			createTestEventDecisionTaskScheduled(7, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(8),
			createTestEventDecisionTaskCompleted(9, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(7),
				StartedEventId:   common.Int64Ptr(8),
			}),
			createTestEventSemaphoreAcquireInitiated(10, "test-semaphore", "1"),
			createTestEventSemaphoreAcquired(11, 10),
			createTestEventDecisionTaskScheduled(12, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(13),
			createTestEventDecisionTaskCompleted(14, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(12),
				StartedEventId:   common.Int64Ptr(13),
			}),
			createTestEventSemaphoreReleased(15, 10),
			createTestEventTimerStarted(16, 3),
			createTestEventTimerFired(17, 3),
			createTestEventDecisionTaskScheduled(18, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(19),
			createTestEventDecisionTaskCompleted(20, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(18),
				StartedEventId:   common.Int64Ptr(19),
			}),
			createTestEventWorkflowExecutionCompleted(21, &shared.WorkflowExecutionCompletedEventAttributes{
				Result:                       testEncodeFunctionArgs(t, getDefaultDataConverter(), "released"),
				DecisionTaskCompletedEventId: common.Int64Ptr(20),
			}),
		},
	}
}

func getTestSemaphoreNotFoundHistory(t *testing.T) *shared.History {
	return &shared.History{
		Events: []*shared.HistoryEvent{
			createTestEventWorkflowExecutionStarted(1, &shared.WorkflowExecutionStartedEventAttributes{
				WorkflowType: &shared.WorkflowType{Name: common.StringPtr(semaphoreTestWorkflowName)},
				TaskList:     testTaskList,
				Input:        testEncodeFunctionArgs(t, getDefaultDataConverter()),
			}),
			createTestEventDecisionTaskScheduled(2, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(3),
			createTestEventDecisionTaskCompleted(4, &shared.DecisionTaskCompletedEventAttributes{}),
			createTestEventSemaphoreAcquireInitiated(5, "test-semaphore", "0"),
			createTestEventSemaphoreAcquireFailed(6, 5, shared.SemaphoreAcquireFailedCauseNotFound),
			createTestEventDecisionTaskScheduled(7, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(8),
			createTestEventDecisionTaskCompleted(9, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(7),
				StartedEventId:   common.Int64Ptr(8),
			}),
			createTestEventWorkflowExecutionCompleted(10, &shared.WorkflowExecutionCompletedEventAttributes{
				Result:                       testEncodeFunctionArgs(t, getDefaultDataConverter(), "not found"),
				DecisionTaskCompletedEventId: common.Int64Ptr(9),
			}),
		},
	}
}

func getTestSemaphoreTokenLostHistory(t *testing.T) *shared.History {
	return &shared.History{
		Events: []*shared.HistoryEvent{
			createTestEventWorkflowExecutionStarted(1, &shared.WorkflowExecutionStartedEventAttributes{
				WorkflowType: &shared.WorkflowType{Name: common.StringPtr(semaphoreTestWorkflowName)},
				TaskList:     testTaskList,
				Input:        testEncodeFunctionArgs(t, getDefaultDataConverter()),
			}),
			createTestEventDecisionTaskScheduled(2, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(3),
			createTestEventDecisionTaskCompleted(4, &shared.DecisionTaskCompletedEventAttributes{}),
			createTestEventSemaphoreAcquireInitiated(5, "test-semaphore", "0"),
			createTestEventSemaphoreAcquired(6, 5),
			createTestEventSemaphoreTokenLost(7, 5),
			createTestEventSemaphoreAcquired(8, 5),
			createTestEventDecisionTaskScheduled(9, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(10),
			createTestEventDecisionTaskCompleted(11, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(9),
				StartedEventId:   common.Int64Ptr(10),
			}),
			createTestEventSemaphoreReleased(12, 5),
			createTestEventTimerStarted(13, 2),
			createTestEventTimerFired(14, 2),
			createTestEventDecisionTaskScheduled(15, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(16),
			createTestEventDecisionTaskCompleted(17, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(15),
				StartedEventId:   common.Int64Ptr(16),
			}),
			createTestEventWorkflowExecutionCompleted(18, &shared.WorkflowExecutionCompletedEventAttributes{
				Result:                       testEncodeFunctionArgs(t, getDefaultDataConverter(), "released"),
				DecisionTaskCompletedEventId: common.Int64Ptr(17),
			}),
		},
	}
}

func getTestSemaphoreTokenLostThenNotFoundHistory(t *testing.T) *shared.History {
	return &shared.History{
		Events: []*shared.HistoryEvent{
			createTestEventWorkflowExecutionStarted(1, &shared.WorkflowExecutionStartedEventAttributes{
				WorkflowType: &shared.WorkflowType{Name: common.StringPtr(semaphoreTestWorkflowName)},
				TaskList:     testTaskList,
				Input:        testEncodeFunctionArgs(t, getDefaultDataConverter()),
			}),
			createTestEventDecisionTaskScheduled(2, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(3),
			createTestEventDecisionTaskCompleted(4, &shared.DecisionTaskCompletedEventAttributes{}),
			createTestEventSemaphoreAcquireInitiated(5, "test-semaphore", "0"),
			createTestEventSemaphoreAcquired(6, 5),
			createTestEventSemaphoreTokenLost(7, 5),
			createTestEventSemaphoreAcquireFailed(8, 5, shared.SemaphoreAcquireFailedCauseNotFound),
			createTestEventDecisionTaskScheduled(9, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(10),
			createTestEventDecisionTaskCompleted(11, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(9),
				StartedEventId:   common.Int64Ptr(10),
			}),
			createTestEventTimerStarted(12, 1),
			createTestEventTimerFired(13, 1),
			createTestEventDecisionTaskScheduled(14, &shared.DecisionTaskScheduledEventAttributes{}),
			createTestEventDecisionTaskStarted(15),
			createTestEventDecisionTaskCompleted(16, &shared.DecisionTaskCompletedEventAttributes{
				ScheduledEventId: common.Int64Ptr(14),
				StartedEventId:   common.Int64Ptr(15),
			}),
			createTestEventWorkflowExecutionCompleted(17, &shared.WorkflowExecutionCompletedEventAttributes{
				Result:                       testEncodeFunctionArgs(t, getDefaultDataConverter(), "released"),
				DecisionTaskCompletedEventId: common.Int64Ptr(16),
			}),
		},
	}
}
