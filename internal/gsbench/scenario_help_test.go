package gsbench

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestParseCLIArgsRoutesScenarioHelpWithoutConfig(t *testing.T) {
	for _, test := range []struct {
		args  []string
		topic string
	}{
		{args: []string{"help", "locks"}, topic: "locks"},
		{args: []string{"help", "504"}, topic: "504"},
		{args: []string{"run", "507", "--help"}, topic: "507"},
		{args: []string{"run", "--help"}, topic: "run"},
	} {
		options, err := ParseCLIArgs(test.args)
		if err != nil {
			t.Fatalf("args=%v error=%v", test.args, err)
		}
		if options.Command != "help" || options.HelpTopic != test.topic {
			t.Fatalf("args=%v options=%+v", test.args, options)
		}
	}
}

func TestPublicScenarioDiscoveryContainsOnlyOptimizedScenarios(t *testing.T) {
	want := make(map[ScenarioCode]bool)
	for _, code := range []ScenarioCode{
		101, 102, 103,
		201, 202, 203, 204, 205, 207, 208,
		401, 402,
		601, 602,
	} {
		want[code] = true
	}
	for code := ScenarioCode(501); code <= 510; code++ {
		want[code] = true
	}
	for code := ScenarioCode(520); code <= 540; code++ {
		want[code] = true
	}
	var stdout, stderr bytes.Buffer
	if code := RunCLI(
		context.Background(),
		[]string{"scenarios"},
		&stdout,
		&stderr,
	); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if got := len(lines) - 1; got != len(want) {
		t.Fatalf("rows=%d want=%d\n%s", got, len(want), stdout.String())
	}
	for _, line := range lines[1:] {
		var code ScenarioCode
		if _, err := fmt.Sscanf(line, "%d", &code); err != nil {
			t.Fatalf("parse %q: %v", line, err)
		}
		if !want[code] {
			t.Fatalf("unoptimized scenario %03d was published", code)
		}
		delete(want, code)
	}
	if len(want) != 0 {
		t.Fatalf("optimized scenarios missing: %v", want)
	}
}

func TestMemoryHelpExpandsEveryOptimizedMemoryScenario(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := RunCLI(
		context.Background(),
		[]string{"help", "memory"},
		&stdout,
		&stderr,
	); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
	text := stdout.String()
	for _, code := range []string{"201", "202", "203", "204", "205", "207", "208"} {
		if !strings.Contains(text, "Scenario "+code+":") {
			t.Fatalf("memory help missing scenario %s\n%s", code, text)
		}
	}
	for _, code := range []string{"206", "209"} {
		if strings.Contains(text, "Scenario "+code+":") {
			t.Fatalf("memory help published scenario %s", code)
		}
	}
	for _, required := range []string{
		"--workers 1 --duration 2m",
		"--plans-per-session 256",
		"--cursors-per-session 256",
		"four memory consumers",
		"quiet observation window",
		"Ctrl+C",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("memory help missing %q\n%s", required, text)
		}
	}
}

func TestLockHelpExpandsEveryOptimizedScenarioAndNoOthers(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := RunCLI(
		context.Background(),
		[]string{"help", "locks"},
		&stdout,
		&stderr,
	); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr.String())
	}
	text := stdout.String()
	if got := strings.Count(text, "\nScenario "); got != 31 {
		t.Fatalf("expanded scenarios=%d want=31", got)
	}
	for _, unpublished := range []string{
		"Scenario 101:", "Scenario 511:", "Scenario 512:", "Scenario 601:",
	} {
		if strings.Contains(text, unpublished) {
			t.Fatalf("lock help contains unpublished scenario %q", unpublished)
		}
	}
	for _, required := range []string{
		"Usage:", "Sessions:", "Duration:", "Method:", "Success:",
		"Ctrl+C:", "Config:",
	} {
		if got := strings.Count(text, required); got != 31 {
			t.Fatalf("field %q count=%d want=31", required, got)
		}
	}
}

func TestScenarioHelpExplainsPerScenarioSessionSemantics(t *testing.T) {
	for _, test := range []struct {
		topic  string
		tokens []string
	}{
		{
			topic: "501",
			tokens: []string{
				"--sessions 10 --chain-depth 3",
				"1 root holder + sessions-1 waiter nodes",
				"maximum depth is chain-depth",
				"transaction-id wait edge",
				"scenario.lock_row_chain.chain_depth",
			},
		},
		{
			topic: "504",
			tokens: []string{
				"gsbench run 504 --sessions 2 --duration 10s",
				"sessions / 2",
				"2..10",
				"40P01",
				"Ctrl+C",
			},
		},
		{
			topic: "507",
			tokens: []string{
				"gsbench run 507 --sessions 2 --duration 30s",
				"1 VACUUM + sessions-1 DDL waiters",
				"gate is not counted",
				"vacuum_hold_targets",
				"vacuum_cost_delay",
				"Ctrl+C",
			},
		},
		{
			topic: "520",
			tokens: []string{
				"1 holder + sessions-1 waiters",
				"AccessShare",
				"AccessExclusive",
				"Ctrl+C",
			},
		},
	} {
		t.Run(test.topic, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := RunCLI(
				context.Background(),
				[]string{"help", test.topic},
				&stdout,
				&stderr,
			)
			if code != 0 {
				t.Fatalf("code=%d stderr=%s", code, stderr.String())
			}
			for _, token := range test.tokens {
				if !strings.Contains(stdout.String(), token) {
					t.Errorf("help missing %q:\n%s", token, stdout.String())
				}
			}
		})
	}
}

func TestScenarioHelpRejectsUnoptimizedOrDeferredScenario(t *testing.T) {
	for _, topic := range []string{"206", "209", "511", "512", "603"} {
		var stdout, stderr bytes.Buffer
		code := RunCLI(
			context.Background(),
			[]string{"help", topic},
			&stdout,
			&stderr,
		)
		if code != 2 ||
			!strings.Contains(stderr.String(), "no optimized help") {
			t.Fatalf(
				"topic=%s code=%d stdout=%q stderr=%q",
				topic,
				code,
				stdout.String(),
				stderr.String(),
			)
		}
	}
}
