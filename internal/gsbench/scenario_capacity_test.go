package gsbench

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestConnectionTargetHonorsInstanceAndSafetyCeilings(t *testing.T) {
	if got := connectionTarget(200, 95, 500); got != 190 {
		t.Fatalf("target=%d", got)
	}
	if got := connectionTarget(1000, 95, 500); got != 500 {
		t.Fatalf("safety-capped target=%d", got)
	}
}

func TestConnectionStateCountsPreserveTotal(t *testing.T) {
	idle, idleTxn, active := connectionStateCounts(100, 60, 20)
	if idle != 60 || idleTxn != 20 || active != 20 {
		t.Fatalf("idle=%d idleTxn=%d active=%d", idle, idleTxn, active)
	}
}

func TestThreadStrategyRequiresRealEnabledPoolForSuccess(t *testing.T) {
	if got := selectThreadStrategy(Capabilities{ThreadPoolEnabled: true, ThreadPoolView: true}); got != "real" {
		t.Fatalf("strategy=%q", got)
	}
	if got := selectThreadStrategy(Capabilities{}); got != "active_backend_fallback" {
		t.Fatalf("strategy=%q", got)
	}
}

func TestThreadStrategyAllowsExplicitAdminRestartPath(t *testing.T) {
	cfg := BenchConfig{
		Run:    RunConfig{ScenarioCodes: []ScenarioCode{402}},
		Safety: SafetyConfig{AllowInstanceParameterChange: true, AllowDatabaseRestart: true, RestartCommand: "restart-db"},
	}
	got := selectThreadStrategyForRun(Capabilities{Admin: true}, cfg)
	if got != "enable_with_restart" {
		t.Fatalf("strategy=%q", got)
	}
	cfg.Run.ScenarioCodes = []ScenarioCode{402, 101}
	if got := selectThreadStrategyForRun(Capabilities{Admin: true}, cfg); got != "active_backend_fallback" {
		t.Fatalf("combined strategy=%q", got)
	}
}

func TestParseThreadPoolWorkers(t *testing.T) {
	actual, idle, ok := ParseThreadPoolWorkers([]string{
		"group 0: actual: 8 idle: 2 pending: 4",
		"group 1: actual: 4 idle: 1 pending: 0",
	})
	if !ok || actual != 12 || idle != 3 {
		t.Fatalf("actual=%d idle=%d ok=%v", actual, idle, ok)
	}
}

func TestThreadPoolReachablePercentHonorsWorkerSafetyCeiling(t *testing.T) {
	if got := threadPoolReachablePercent(800, 640); got != 80 {
		t.Fatalf("reachable percent=%v, want 80", got)
	}
	if got := threadPoolReachablePercent(400, 640); got != 100 {
		t.Fatalf("pool-sized safety ceiling reachable percent=%v, want 100", got)
	}
}

func TestThreadPoolVerificationReportsUnreachableSafetyBound(t *testing.T) {
	result := verifyThreadPoolResult(
		95,
		ControlResult{Actual: 1, ReachableMax: 80, Workers: 1},
		true,
		1,
	)
	if result.Outcome != OutcomeFailed ||
		!strings.Contains(result.Message, "unreachable") ||
		!strings.Contains(result.Message, "80.0%") {
		t.Fatalf("result=%+v", result)
	}
}

func TestThreadPoolVerificationAcceptsSustainedReachableTargetBand(t *testing.T) {
	result := verifyThreadPoolResult(
		75,
		ControlResult{
			Reached: true, Actual: 72.1, ReachableMax: 80, Workers: 577,
		},
		true,
		10,
	)
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("result=%+v", result)
	}
}

func TestThreadPoolVerificationRequiresConsecutiveTargetSamples(t *testing.T) {
	result := verifyThreadPoolResult(
		75,
		ControlResult{
			Reached: false, Actual: 76, ReachableMax: 80, Workers: 600,
		},
		true,
		10,
	)
	if result.Outcome != OutcomeFailed {
		t.Fatalf("single target sample result=%+v", result)
	}
}

func TestThreadPoolVerificationUsesControllerToleranceForReachability(t *testing.T) {
	result := verifyThreadPoolResult(
		82,
		ControlResult{
			Reached: true, Actual: 79, ReachableMax: 80, Workers: 640,
		},
		true,
		10,
	)
	if result.Outcome != OutcomeSuccess {
		t.Fatalf("target-band result=%+v", result)
	}
}

func TestThreadPoolFeedbackRampsToReachableBandAndSustainsIt(t *testing.T) {
	actuator := &fakeActuator{}
	controller := Controller{
		Config: ControllerConfig{
			Target: 75, Tolerance: 3, MinWorkers: 1, MaxWorkers: 640,
			RequiredSamples: 3, Interval: time.Millisecond,
		},
		Actuator: actuator,
		Sample: func(context.Context) Sample {
			return Sample{
				Available:    true,
				Value:        float64(actuator.target) / 800 * 100,
				ReachableMax: 80,
			}
		},
	}

	result := controller.Run(context.Background())

	if !result.Reached || result.Workers != 577 || result.Samples != 12 {
		t.Fatalf("result=%+v history=%v", result, actuator.history)
	}
	if len(actuator.history) < 2 ||
		actuator.history[0] != 1 ||
		actuator.history[1] != 65 {
		t.Fatalf("thread-pool ramp history=%v", actuator.history)
	}
}

func TestThreadPoolHoldSkipsWaitAfterUnreachableCeiling(t *testing.T) {
	scenario := &ThreadScenario{control: ControlResult{
		Ceiling: true, ReachableMax: 80,
	}}
	runtime := &Runtime{Config: BenchConfig{
		Run: RunConfig{Duration: 200 * time.Millisecond},
	}}

	started := time.Now()
	if err := scenario.Hold(context.Background(), runtime); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed >= 50*time.Millisecond {
		t.Fatalf("unreachable thread-pool hold took %s", elapsed)
	}
}

func TestDynamicMemoryStatementsUseHashSortAndAggregate(t *testing.T) {
	joined := strings.ToUpper(strings.Join(DynamicMemoryStatements("gsbench"), "\n"))
	for _, required := range []string{"JOIN", "GROUP BY", "ORDER BY", "SUM("} {
		if !strings.Contains(joined, required) {
			t.Errorf("memory statements missing %q: %s", required, joined)
		}
	}
}

func TestCapacityVerificationDoesNotPromoteFallback(t *testing.T) {
	if got := verifyCapacityResult("thread_pool", 95, 96, true, 10).Outcome; got != OutcomeSuccess {
		t.Fatalf("real outcome=%s", got)
	}
	if got := verifyCapacityResult("thread_pool", 95, 96, false, 10).Outcome; got != OutcomeDegraded {
		t.Fatalf("fallback outcome=%s", got)
	}
	if got := verifyCapacityResult("thread_pool", 95, 40, true, 10).Outcome; got != OutcomeFailed {
		t.Fatalf("missed-target outcome=%s", got)
	}
}
