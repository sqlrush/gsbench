package gsbench

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/sqlrush/gsbench/internal/sqlshape"
)

var workloadBindMarkerRE = regexp.MustCompile(`\$\d+|\?|(^|[^:]):[A-Za-z_][A-Za-z0-9_]*`)

type cachedWorkloadPlan struct {
	Scenario  string
	Signature string
	SQLText   string
	PlanText  string
}

type workloadPlanStore interface {
	Explain(context.Context, string) (string, error)
	Cache(context.Context, string, string, string, string) error
}

type databaseWorkloadPlanStore struct {
	runtime *Runtime
}

type planCacheMutation struct {
	deleteSQL    string
	insertSQL    string
	scenarioCode ScenarioCode
}

func planCacheMutationFor(schema, scenario string) (planCacheMutation, error) {
	quotedSchema, ok := quoteDatasetSchema(schema)
	if !ok {
		return planCacheMutation{}, fmt.Errorf(
			"unsafe dataset schema %q",
			schema,
		)
	}
	definition, err := DefaultScenarioCatalog().Resolve(scenario)
	if err != nil {
		return planCacheMutation{}, err
	}
	table := quotedSchema + ".meta_plan_cache"
	return planCacheMutation{
		deleteSQL: "DELETE FROM " + table +
			" WHERE signature=$1 AND scenario_code=$2",
		insertSQL: "INSERT INTO " + table +
			"(signature,scenario_code,sql_text,plan_text) VALUES($1,$2,$3,$4)",
		scenarioCode: definition.Code,
	}, nil
}

func (s databaseWorkloadPlanStore) Explain(ctx context.Context, sqlText string) (string, error) {
	return explainLiteral(ctx, s.runtime.Database, sqlText)
}

func (s databaseWorkloadPlanStore) Cache(
	ctx context.Context,
	scenario, signature, sqlText, planText string,
) error {
	schema := s.runtime.Config.Data.Schema
	mutation, err := planCacheMutationFor(schema, scenario)
	if err != nil {
		return err
	}
	return replaceCachedWorkloadPlan(
		ctx,
		databaseDatasetTransactionBeginner{db: s.runtime.Database},
		mutation,
		signature,
		sqlText,
		planText,
	)
}

func replaceCachedWorkloadPlan(
	ctx context.Context,
	beginner datasetTransactionBeginner,
	mutation planCacheMutation,
	signature, sqlText, planText string,
) error {
	tx, err := beginner.BeginDatasetTransaction(ctx)
	if err != nil {
		return fmt.Errorf("begin plan cache transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if _, err := tx.ExecContext(
		ctx,
		mutation.deleteSQL,
		signature,
		int(mutation.scenarioCode),
	); err != nil {
		return fmt.Errorf("delete existing plan: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		mutation.insertSQL,
		signature,
		int(mutation.scenarioCode),
		sqlText,
		planText,
	); err != nil {
		return fmt.Errorf("insert plan: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit plan cache transaction: %w", err)
	}
	committed = true
	return nil
}

// EnsureWorkloadPlans proves every workload statement is literal, explainable,
// and durably cached before a scenario starts executing it.
func EnsureWorkloadPlans(
	ctx context.Context,
	runtime *Runtime,
	scenario string,
	sqls []string,
) error {
	if runtime == nil || runtime.Database == nil {
		return fmt.Errorf("scenario %s plan preflight database is unavailable", scenario)
	}
	return ensureWorkloadPlans(
		ctx,
		databaseWorkloadPlanStore{runtime: runtime},
		scenario,
		sqls,
	)
}

func ensureWorkloadPlans(
	ctx context.Context,
	store workloadPlanStore,
	scenario string,
	sqls []string,
) error {
	for _, sqlText := range uniqueSQLTexts(sqls) {
		if workloadBindMarkerRE.MatchString(sqlText) {
			return fmt.Errorf("scenario %s workload SQL contains bind marker: %s", scenario, sqlText)
		}
		planText, err := store.Explain(ctx, sqlText)
		if err != nil {
			return fmt.Errorf("scenario %s explain workload: %w", scenario, err)
		}
		if !looksLikeWorkloadPlan(planText) {
			return fmt.Errorf("scenario %s returned empty or unparseable plan", scenario)
		}
		signature := sqlshape.Signature(sqlText)
		if err := store.Cache(ctx, scenario, signature, sqlText, planText); err != nil {
			return fmt.Errorf("scenario %s cache workload plan: %w", scenario, err)
		}
	}
	return nil
}

func uniqueSQLTexts(sqls []string) []string {
	seen := make(map[string]bool, len(sqls))
	out := make([]string, 0, len(sqls))
	for _, sqlText := range sqls {
		sqlText = strings.TrimSpace(sqlText)
		if sqlText == "" || seen[sqlText] {
			continue
		}
		seen[sqlText] = true
		out = append(out, sqlText)
	}
	return out
}

func looksLikeWorkloadPlan(planText string) bool {
	return strings.Contains(strings.ToLower(planText), "cost=")
}
