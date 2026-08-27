package gsbench

import (
	"strings"
	"testing"
)

func TestConfigLoadsOptimizedLockSessionDefaults(t *testing.T) {
	cfg, err := LoadConfig(writeTestConfig(t, minimalConfig()), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range optimizedLockScenarioCodes() {
		sessions, _, ok := cfg.LockWorkloads.For(code)
		if !ok || sessions != 2 {
			t.Errorf("scenario %03d sessions=%d ok=%v", code, sessions, ok)
		}
	}
	for _, code := range []ScenarioCode{511, 512} {
		if _, _, ok := cfg.LockWorkloads.For(code); ok {
			t.Errorf("deferred scenario %03d accepted sessions config", code)
		}
	}
}

func TestConfigLoadsOptimizedLockSessionSettings(t *testing.T) {
	body := minimalConfig() + `
[scenario.lock_deadlock]
sessions = 4
[scenario.lock_ddl_blocks_dml]
sessions = 3
[scenario.lock_select_blocks_ddl]
sessions = 4
[scenario.lock_vacuum_blocks_ddl]
sessions = 5
[scenario.lock_ddl_blocks_vacuum]
sessions = 6
[scenario.lock_createindex_blocks_dml]
sessions = 7
[scenario.lock_dml_blocks_createindex]
sessions = 8
[scenario.lock_mode_matrix]
sessions = 9
`
	cfg, err := LoadConfig(writeTestConfig(t, body), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[ScenarioCode]int{
		504: 4, 505: 3, 506: 4, 507: 5, 508: 6,
		509: 7, 510: 8, 520: 9, 540: 9,
	}
	for code, expected := range want {
		sessions, _, ok := cfg.LockWorkloads.For(code)
		if !ok || sessions != expected {
			t.Errorf(
				"scenario %03d sessions=%d ok=%v want=%d",
				code,
				sessions,
				ok,
				expected,
			)
		}
	}
}

func TestLockSessionOverrideAppliesToEverySelectedOptimizedScenario(t *testing.T) {
	body := strings.Replace(
		minimalConfig(),
		"scenarios = tp_cpu",
		"scenarios = 504,505,507,510,520,540",
		1,
	)
	cfg, err := LoadConfig(
		writeTestConfig(t, body),
		Overrides{Sessions: 4},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range cfg.Run.ScenarioCodes {
		sessions, _, ok := cfg.LockWorkloads.For(code)
		if !ok || sessions != 4 {
			t.Errorf("scenario %03d sessions=%d ok=%v", code, sessions, ok)
		}
	}
}

func TestLockSessionOverrideValidatesDeadlockAndPublicationBoundary(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{name: "odd deadlock count", args: []string{"run", "504", "--sessions=3"}, want: "even"},
		{name: "too many deadlock sessions", args: []string{"run", "504", "--sessions=12"}, want: "2..10"},
		{name: "deferred distributed lock", args: []string{"run", "511", "--sessions=2"}, want: "optimized"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseCLIArgs(test.args)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error=%v want substring %q", err, test.want)
			}
		})
	}
}
