// Copyright (c) 2017-2020 Uber Technologies Inc.
// Portions of the Software are attributed to Copyright (c) 2020 Temporal Technologies Inc.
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

package internal

// All code in this file is private to the package.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/cadence/internal/common/debug"
	"go.uber.org/cadence/internal/worker"

	"github.com/jonboulle/clockwork"
	"github.com/uber-go/tally"
	"go.uber.org/zap"
	"golang.org/x/time/rate"

	"github.com/opentracing/opentracing-go"

	"go.uber.org/cadence/.gen/go/shared"
	"go.uber.org/cadence/internal/common/backoff"
	"go.uber.org/cadence/internal/common/metrics"
	"go.uber.org/cadence/internal/common/util"
)

const (
	retryPollOperationInitialInterval = 20 * time.Millisecond
	retryPollOperationMaxInterval     = 10 * time.Second
)

var (
	pollOperationRetryPolicy       = createPollRetryPolicy()
	concurrentTaskHistogramBuckets = tally.ValueBuckets{0, 10, 20, 50, 100, 150, 200, 400, 600, 800, 1000, 1500, 2000, 3000, 5000, 10000}
)

var errShutdown = errors.New("worker shutting down")

type (
	// resultHandler that returns result
	resultHandler   func(result []byte, err error)
	laResultHandler func(lar *localActivityResultWrapper)

	localActivityResultWrapper struct {
		err     error // internal error type, possibly containing encoded user-error data
		result  []byte
		attempt int32
		backoff time.Duration
	}

	// workflowEnvironment Represents the environment for workflow/decider.
	// Should only be used within the scope of workflow definition
	workflowEnvironment interface {
		asyncActivityClient
		localActivityClient
		workflowTimerClient
		SideEffect(f func() ([]byte, error), callback resultHandler)
		GetVersion(changeID string, minSupported, maxSupported Version, opts ...GetVersionOption) Version
		WorkflowInfo() *WorkflowInfo
		Complete(result []byte, err error)
		RegisterCancelHandler(handler func())
		RequestCancelChildWorkflow(domainName, workflowID string)
		RequestCancelExternalWorkflow(domainName, workflowID, runID string, callback resultHandler)
		ExecuteChildWorkflow(params executeWorkflowParams, callback resultHandler, startedHandler func(r WorkflowExecution, e error)) error
		GetLogger() *zap.Logger
		GetMetricsScope() tally.Scope
		RegisterSignalHandler(handler func(name string, input []byte))
		SignalExternalWorkflow(domainName, workflowID, runID, signalName string, input []byte, arg interface{}, childWorkflowOnly bool, callback resultHandler)
		RegisterQueryHandler(handler func(queryType string, queryArgs []byte) ([]byte, error))
		IsReplaying() bool
		MutableSideEffect(id string, f func() interface{}, equals func(a, b interface{}) bool) Value
		GetDataConverter() DataConverter
		AddSession(sessionInfo *SessionInfo)
		RemoveSession(sessionID string)
		GetContextPropagators() []ContextPropagator
		GetTracer() opentracing.Tracer
		UpsertSearchAttributes(attributes map[string]interface{}) error
		AcquireSemaphore(name string, waitTimeoutSeconds int32, callback resultHandler) *semaphoreAcquireInfo
		ReleaseSemaphore(acquireID string)
		GetRegistry() *registry
		GetWorkflowInterceptors() []WorkflowInterceptorFactory
		GetFeatureFlags() FeatureFlags
	}

	// WorkflowDefinition wraps the code that can execute a workflow.
	workflowDefinition interface {
		Execute(env workflowEnvironment, header *shared.Header, input []byte)
		// OnDecisionTaskStarted is called for each non timed out startDecision event.
		// Executed after all history events since the previous decision are applied to workflowDefinition
		OnDecisionTaskStarted()
		StackTrace() string // Stack trace of all coroutines owned by the Dispatcher instance

		// KnownQueryTypes returns a list of known query types of the workflowOptions with BuiltinQueryTypes
		KnownQueryTypes() []string
		Close()
	}

	// baseWorkerOptions options to configure base worker.
	baseWorkerOptions struct {
		pollerAutoScaler              AutoScalerOptions
		pollerCountWithoutAutoScaling int
		pollerRate                    int
		maxConcurrentTask             int
		maxTaskPerSecond              float64
		taskWorker                    taskPoller
		identity                      string
		workerType                    string
		shutdownTimeout               time.Duration
		userContextCancel             context.CancelFunc
		host                          string
		pollerTracker                 debug.PollerTracker
	}

	// baseWorker that wraps worker activities.
	baseWorker struct {
		options              baseWorkerOptions
		isWorkerStarted      bool
		shutdownCh           chan struct{}  // Channel used to shut down the go routines.
		shutdownWG           sync.WaitGroup // The WaitGroup for shutting down existing routines.
		pollLimiter          *rate.Limiter
		taskLimiter          *rate.Limiter
		limiterContext       context.Context
		limiterContextCancel context.CancelCauseFunc
		retrier              *backoff.ConcurrentRetrier // Service errors back off retrier
		logger               *zap.Logger
		metricsScope         tally.Scope

		concurrency           *worker.ConcurrencyLimit
		concurrencyAutoScaler *worker.ConcurrencyAutoScaler
		taskQueueCh           chan interface{}
		sessionTokenBucket    *sessionTokenBucket
	}

	polledTask struct {
		task interface{}
	}
)

func createPollRetryPolicy() backoff.RetryPolicy {
	policy := backoff.NewExponentialRetryPolicy(retryPollOperationInitialInterval)
	policy.SetMaximumInterval(retryPollOperationMaxInterval)

	// NOTE: We don't use expiration interval since we don't use retries from retrier class.
	// We use it to calculate next backoff. We have additional layer that is built on poller
	// in the worker layer for to add some middleware for any poll retry that includes
	// (a) rate limiting across pollers (b) back-off across pollers when server is busy
	policy.SetExpirationInterval(backoff.NoInterval) // We don't ever expire
	return policy
}

func newBaseWorker(options baseWorkerOptions, logger *zap.Logger, metricsScope tally.Scope, sessionTokenBucket *sessionTokenBucket) *baseWorker {
	ctx, cancel := context.WithCancelCause(context.Background())
	logger = logger.With(zap.String(tagWorkerType, options.workerType))
	metricsScope = tagScope(metricsScope, tagWorkerType, options.workerType)

	concurrency := &worker.ConcurrencyLimit{
		PollerPermit: worker.NewResizablePermit(options.pollerCountWithoutAutoScaling),
		TaskPermit:   worker.NewResizablePermit(options.maxConcurrentTask),
	}

	var concurrencyAS *worker.ConcurrencyAutoScaler
	if pollerOptions := options.pollerAutoScaler; pollerOptions.Enabled {
		concurrency = &worker.ConcurrencyLimit{
			PollerPermit: worker.NewResizablePermit(pollerOptions.PollerInitCount),
			TaskPermit:   worker.NewResizablePermit(options.maxConcurrentTask),
		}
		concurrencyAS = worker.NewConcurrencyAutoScaler(worker.ConcurrencyAutoScalerInput{
			Concurrency:              concurrency,
			Cooldown:                 pollerOptions.Cooldown,
			PollerMaxCount:           pollerOptions.PollerMaxCount,
			PollerMinCount:           pollerOptions.PollerMinCount,
			PollerWaitTimeUpperBound: pollerOptions.PollerWaitTimeUpperBound,
			PollerWaitTimeLowerBound: pollerOptions.PollerWaitTimeLowerBound,
			Logger:                   logger,
			Scope:                    metricsScope,
			Clock:                    clockwork.NewRealClock(),
		})
	}

	bw := &baseWorker{
		options:               options,
		shutdownCh:            make(chan struct{}),
		taskLimiter:           rate.NewLimiter(rate.Limit(options.maxTaskPerSecond), 1),
		retrier:               backoff.NewConcurrentRetrier(pollOperationRetryPolicy),
		logger:                logger,
		metricsScope:          metricsScope,
		concurrency:           concurrency,
		concurrencyAutoScaler: concurrencyAS,
		taskQueueCh:           make(chan interface{}), // no buffer, so poller only able to poll new task after previous is dispatched.
		limiterContext:        ctx,
		limiterContextCancel:  cancel,
		sessionTokenBucket:    sessionTokenBucket,
	}
	if options.pollerRate > 0 {
		bw.pollLimiter = rate.NewLimiter(rate.Limit(options.pollerRate), 1)
	}
	return bw
}

// Start starts a fixed set of routines to do the work.
func (bw *baseWorker) Start() {
	if bw.isWorkerStarted {
		return
	}

	bw.metricsScope.Counter(metrics.WorkerStartCounter).Inc(1)

	bw.concurrencyAutoScaler.Start()

	maxPollerCount := bw.options.pollerCountWithoutAutoScaling
	if bw.options.pollerAutoScaler.Enabled {
		maxPollerCount = bw.options.pollerAutoScaler.PollerMaxCount
	}
	for i := 0; i < maxPollerCount; i++ {
		bw.shutdownWG.Add(1)
		go bw.runPoller()
	}

	bw.shutdownWG.Add(1)
	go bw.runTaskDispatcher()

	bw.isWorkerStarted = true
	traceLog(func() {
		bw.logger.Info("Started Worker",
			zap.Int("PollerCountWithoutAutoScaling", bw.options.pollerCountWithoutAutoScaling),
			zap.Int("MaxConcurrentTask", bw.options.maxConcurrentTask),
			zap.Float64("MaxTaskPerSecond", bw.options.maxTaskPerSecond),
			zap.Bool("AutoscalerEnabled", bw.options.pollerAutoScaler.Enabled),
			zap.Int("AutoscalerPollerMaxCount", bw.options.pollerAutoScaler.PollerMaxCount),
			zap.Int("AutoscalerPollerMinCount", bw.options.pollerAutoScaler.PollerMinCount),
			zap.Int("AutoscalerPollerInitialCount", bw.options.pollerAutoScaler.PollerInitCount),
		)
	})
}

func (bw *baseWorker) isShutdown() bool {
	select {
	case <-bw.shutdownCh:
		return true
	default:
		return false
	}
}

func (bw *baseWorker) runPoller() {
	defer bw.shutdownWG.Done()
	defer bw.options.pollerTracker.Start().Stop()

	bw.metricsScope.Counter(metrics.PollerStartCounter).Inc(1)

	for {
		permitChannel, channelDone := bw.concurrency.TaskPermit.AcquireChan(bw.limiterContext)
		select {
		case <-bw.shutdownCh:
			channelDone()
			return
		case <-permitChannel: // don't poll unless there is a task permit
			channelDone()
			// TODO move to a centralized place inside the worker
			// emit metrics on concurrent task permit quota and current task permit count
			// NOTE task permit doesn't mean there is a task running, it still needs to poll until it gets a task to process
			// thus the metrics is only an estimated value of how many tasks are running concurrently
			bw.metricsScope.Histogram(metrics.ConcurrentTaskQuota, concurrentTaskHistogramBuckets).RecordValue(float64(bw.concurrency.TaskPermit.Quota()))
			bw.metricsScope.Histogram(metrics.PollerRequestBufferUsage, concurrentTaskHistogramBuckets).RecordValue(float64(bw.concurrency.TaskPermit.Count()))
			if bw.sessionTokenBucket != nil {
				bw.sessionTokenBucket.waitForAvailableToken()
			}
			bw.pollTask()
		}
	}
}

func (bw *baseWorker) runTaskDispatcher() {
	defer bw.shutdownWG.Done()

	for {
		// wait for new task or shutdown
		select {
		case <-bw.shutdownCh:
			return
		case task := <-bw.taskQueueCh:
			// for non-polled-task (local activity result as task), we don't need to rate limit
			_, isPolledTask := task.(*polledTask)
			if isPolledTask && bw.taskLimiter.Wait(bw.limiterContext) != nil {
				if bw.isShutdown() {
					return
				}
			}
			bw.shutdownWG.Add(1)
			go bw.processTask(task)
		}
	}
}

/*
There are three types of constraint on polling tasks:
1. poller auto scaler is to constraint number of concurrent pollers
2. retrier is a backoff constraint on errors
3. limiter is a per-second constraint
*/
func (bw *baseWorker) pollTask() {
	var err error
	var task interface{}

	if pErr := bw.concurrency.PollerPermit.Acquire(bw.limiterContext); pErr == nil {
		defer bw.concurrency.PollerPermit.Release()
	} else {
		if !errors.Is(context.Cause(bw.limiterContext), errShutdown) { // don't log on shutdown
			bw.logger.Warn("poller permit acquire error", zap.Error(pErr))
		}
		return // don't try to poll without a permit, will retry on next poll
	}

	bw.retrier.Throttle()
	if bw.pollLimiter == nil || bw.pollLimiter.Wait(bw.limiterContext) == nil {
		task, err = bw.options.taskWorker.PollTask()
		if err != nil && enableVerboseLogging {
			bw.logger.Debug("Failed to poll for task.", zap.Error(err))
		}
		if err != nil {
			if isNonRetriableError(err) {
				bw.logger.Error("Worker received non-retriable error from PollTask; continue polling.", zap.Error(err)) //Report error and continue polling
			}
			bw.retrier.Failed()
		} else {
			bw.retrier.Succeeded()
			if t, ok := task.(autoConfigHintAwareTask); ok {
				bw.concurrencyAutoScaler.ProcessPollerHint(t.getAutoConfigHint())
			}
		}
	}

	if task != nil {
		select {
		case bw.taskQueueCh <- &polledTask{task}:
		case <-bw.shutdownCh:
		}
	} else {
		bw.concurrency.TaskPermit.Release() // poll failed, trigger a new poll by returning a task permit
	}
}

func isNonRetriableError(err error) bool {
	if err == nil {
		return false
	}
	switch err.(type) {
	case *shared.BadRequestError,
		*shared.ClientVersionNotSupportedError:
		return true
	}
	return false
}

func (bw *baseWorker) processTask(task interface{}) {
	defer bw.shutdownWG.Done()
	// If the task is from poller, after processing it we would need to request a new poll. Otherwise, the task is from
	// local activity worker, we don't need a new poll from server.
	polledTask, isPolledTask := task.(*polledTask)
	if isPolledTask {
		task = polledTask.task
	}
	defer func() {
		if p := recover(); p != nil {
			bw.metricsScope.Counter(metrics.WorkerPanicCounter).Inc(1)
			topLine := fmt.Sprintf("base worker for %s [panic]:", bw.options.workerType)
			st := getStackTraceRaw(topLine, 7, 0)
			bw.logger.Error("Unhandled panic.",
				zap.String(tagPanicError, fmt.Sprintf("%v", p)),
				zap.String(tagPanicStack, st))
		}

		if isPolledTask {
			bw.concurrency.TaskPermit.Release() // task processed, trigger a new poll by returning a task permit
		}
	}()
	err := bw.options.taskWorker.ProcessTask(task)
	if err != nil {
		if isClientSideError(err) {
			bw.logger.Info("Task processing failed with client side error", zap.Error(err))
		} else {
			bw.logger.Info("Task processing failed with error", zap.Error(err))
		}
	}
}

func (bw *baseWorker) Run() {
	bw.Start()
	d := <-getKillSignal()
	traceLog(func() {
		bw.logger.Info("Worker has been killed", zap.String("Signal", d.String()))
	})
	bw.Stop()
}

// Stop is a blocking call and cleans up all the resources associated with worker.
func (bw *baseWorker) Stop() {
	if !bw.isWorkerStarted {
		return
	}
	close(bw.shutdownCh)
	bw.limiterContextCancel(errShutdown)
	bw.concurrencyAutoScaler.Stop()

	if success := util.AwaitWaitGroup(&bw.shutdownWG, bw.options.shutdownTimeout); !success {
		traceLog(func() {
			bw.logger.Info("Worker graceful shutdown timed out.", zap.Duration("Shutdown timeout", bw.options.shutdownTimeout))
		})
	}

	// Close context
	if bw.options.userContextCancel != nil {
		bw.options.userContextCancel()
	}
	return
}
