package gsbench

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pq "gitcode.com/opengauss/openGauss-connector-go-pq"
)

func TestVacuumCommandModesAndFullOptIn(t *testing.T) {
	if got, err := VacuumCommand("gsbench", "vacuum", false); err != nil || got != "VACUUM gsbench.vacuum_targets" {
		t.Fatalf("command=%q err=%v", got, err)
	}
	if got, err := VacuumCommand("gsbench", "analyze", false); err != nil || got != "VACUUM ANALYZE gsbench.vacuum_targets" {
		t.Fatalf("command=%q err=%v", got, err)
	}
	if _, err := VacuumCommand("gsbench", "full", false); err == nil {
		t.Fatal("VACUUM FULL should require opt-in")
	}
	if got, err := VacuumCommand("gsbench", "full", true); err != nil || got != "VACUUM FULL gsbench.vacuum_targets" {
		t.Fatalf("command=%q err=%v", got, err)
	}
}

func TestVacuumPressureUsesSlowdownAsDirectionalEvidence(t *testing.T) {
	result := EvaluateVacuumRegression(10*time.Millisecond, 16*time.Millisecond, 1.5, true)
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("result=%+v", result)
	}
	result = EvaluateVacuumRegression(10*time.Millisecond, 11*time.Millisecond, 1.5, true)
	if result.Outcome != OutcomeSuccess ||
		result.Evidence[0].Actual != 1.1 {
		t.Fatalf("completed pressure result=%+v", result)
	}
	for _, result := range []Result{
		EvaluateVacuumRegression(0, 11*time.Millisecond, 1.5, true),
		EvaluateVacuumRegression(10*time.Millisecond, 0, 1.5, true),
		EvaluateVacuumRegression(10*time.Millisecond, 11*time.Millisecond, 1.5, false),
	} {
		if result.Outcome != OutcomeFailed {
			t.Fatalf("missing pressure evidence result=%+v", result)
		}
	}
}

func TestVacuumHoldNormalizesDriverCancellationAfterRunContextEnds(t *testing.T) {
	driverCancellation := errors.New(
		"pq: canceling statement due to user request",
	)

	canceledContext, cancel := context.WithCancel(context.Background())
	cancel()
	if got := normalizeVacuumHoldMeasurementError(
		canceledContext,
		driverCancellation,
	); !errors.Is(got, context.Canceled) {
		t.Fatalf("canceled Hold error=%v, want context cancellation", got)
	}

	deadlineContext, cancelDeadline := context.WithTimeout(
		context.Background(),
		time.Nanosecond,
	)
	defer cancelDeadline()
	<-deadlineContext.Done()
	if got := normalizeVacuumHoldMeasurementError(
		deadlineContext,
		driverCancellation,
	); !errors.Is(got, context.DeadlineExceeded) {
		t.Fatalf("expired Hold error=%v, want context deadline", got)
	}
}

func TestVacuumHoldPreservesLiveCancellationAndRealMeasurementErrors(
	t *testing.T,
) {
	driverCancellation := errors.New(
		"pq: canceling statement due to user request",
	)
	if got := normalizeVacuumHoldMeasurementError(
		context.Background(),
		driverCancellation,
	); !errors.Is(got, driverCancellation) {
		t.Fatalf("live driver cancellation was lost: %v", got)
	}

	canceledContext, cancel := context.WithCancel(context.Background())
	cancel()
	realError := errors.New("permission denied reading vacuum_targets")
	if got := normalizeVacuumHoldMeasurementError(
		canceledContext,
		realError,
	); !errors.Is(got, realError) {
		t.Fatalf("real measurement error was lost after Hold deadline: %v", got)
	}
}

func TestVacuumVerifyPreservesAsynchronousCommandFailure(t *testing.T) {
	commandError := errors.New("permission denied for relation vacuum_targets")
	done := make(chan error, 1)
	done <- commandError
	scenario := &VacuumScenario{
		baseline:   10 * time.Millisecond,
		foreground: []time.Duration{20 * time.Millisecond},
		done:       done,
		started:    true,
		minimum:    1.5,
	}

	result, err := scenario.Verify(context.Background(), nil)
	if !errors.Is(err, commandError) {
		t.Fatalf("Verify error=%v, want command error", err)
	}
	if result.Outcome != OutcomeFailed ||
		!strings.Contains(result.Message, commandError.Error()) {
		t.Fatalf("Verify result=%+v, want FAILED command result", result)
	}

	// Verify consumes the channel result once and Stop must reuse the cached
	// command result rather than block on an already-drained channel.
	if err := scenario.Stop(context.Background(), nil); !errors.Is(err, commandError) {
		t.Fatalf("Stop error=%v, want cached command error", err)
	}
}

func TestVacuumStopIgnoresOnlyExpectedActiveCancellation(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "context canceled", err: context.Canceled},
		{
			name: "database cancellation",
			err: &pq.Error{
				Code:    pq.ErrorCode("57014"),
				Message: "canceling statement due to user request",
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			done := make(chan error, 1)
			done <- test.err
			cancelCalls := 0
			scenario := &VacuumScenario{
				cancel: func() { cancelCalls++ },
				done:   done,
			}

			if err := scenario.Stop(context.Background(), nil); err != nil {
				t.Fatalf("Stop error=%v, want expected cancellation ignored", err)
			}
			if cancelCalls != 1 {
				t.Fatalf("cancel calls=%d, want 1", cancelCalls)
			}
		})
	}
}

func TestVacuumVerifyAcceptsCompletedOrRunningCommandWithForegroundProbe(
	t *testing.T,
) {
	tests := []struct {
		name string
		done chan error
	}{
		{
			name: "completed",
			done: func() chan error {
				done := make(chan error, 1)
				done <- nil
				return done
			}(),
		},
		{name: "still running", done: make(chan error, 1)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scenario := &VacuumScenario{
				baseline:   10 * time.Millisecond,
				foreground: []time.Duration{20 * time.Millisecond},
				done:       test.done,
				started:    true,
				minimum:    1.5,
			}
			result, err := scenario.Verify(context.Background(), nil)
			if err != nil || result.Outcome != OutcomeSuccess {
				t.Fatalf("Verify result=%+v err=%v, want SUCCESS", result, err)
			}
		})
	}
}

func TestVacuumStopIsBoundedWhenCommandDoesNotExit(t *testing.T) {
	scenario := &VacuumScenario{
		cancel: func() {},
		done:   make(chan error),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	started := time.Now()
	err := scenario.Stop(ctx, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop error=%v, want deadline exceeded", err)
	}
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("Stop took %s, want bounded shutdown", elapsed)
	}
}
