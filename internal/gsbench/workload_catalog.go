package gsbench

import "fmt"

// ScenarioWorkloadStatements returns one complete literal SQL statement for
// every plannable workload shape a scenario can execute.
func ScenarioWorkloadStatements(runtime *Runtime, scenario string) ([]string, error) {
	if runtime == nil {
		return nil, fmt.Errorf("runtime is unavailable")
	}
	schema := runtime.Config.Data.Schema
	switch scenario {
	case "tp_cpu":
		return TPStatements(schema, 42, 9001, 1000), nil
	case "ap_cpu":
		scanRows := runtimeInt(runtime, "scenario.ap_cpu.scan_rows", defaultAPScanRows)
		return APStatements(schema, scanRows)
	case "mixed_cpu":
		scanRows := runtimeInt(runtime, "scenario.mixed_cpu.scan_rows", defaultAPScanRows)
		ap, err := APStatements(schema, scanRows)
		if err != nil {
			return nil, err
		}
		return append(TPStatements(schema, 42, 9001, 1000), ap...), nil
	case "memory_sharedbuffer_churn":
		return memoryChurnStatements(schema)
	case "memory_plancache_growth":
		return memoryObjectPlanStatements(schema, true, false)
	case "memory_session_context_growth":
		return memoryObjectPlanStatements(schema, false, true)
	case "memory_total_pressure":
		statements, err := totalMemoryPlanStatements(runtime)
		if err != nil {
			return nil, err
		}
		objects, err := memoryObjectPlanStatements(schema, true, true)
		return append(statements, objects...), err
	case "memory_retention":
		return memoryObjectPlanStatements(schema, true, true)
	case "lock_row_chain":
		return []string{rowUpdate(schema, "lock_targets", 1)}, nil
	case "lock_table_exclusive":
		return []string{
			"SELECT count(*) FROM " + schema + ".lock_table_targets",
		}, nil
	case "lock_ddl_wait":
		return []string{rowUpdate(schema, "lock_ddl_targets", 1)}, nil
	case "connection_pool":
		return []string{"SELECT 1", "SELECT pg_sleep(1)"}, nil
	case "thread_pool":
		return []string{"SELECT pg_sleep(1)"}, nil
	case "vacuum_pressure":
		return []string{
			vacuumForegroundSQL(schema),
			"UPDATE " + schema + ".vacuum_targets SET version=version+1,payload=payload||'x',updated_at=current_timestamp",
		}, nil
	}
	if catalogDefinition, err := DefaultScenarioCatalog().Resolve(scenario); err == nil &&
		isOptimizedLockScenario(catalogDefinition.Code) {
		definition, ok := lockDefinitionForCode(
			catalogDefinition.Code,
			schema,
			"plan_preflight",
		)
		if !ok {
			return nil, errLockDefinitionUnavailable(catalogDefinition.Code)
		}
		switch catalogDefinition.Code {
		case 504:
			return append([]string(nil), definition.HolderSQL[:1]...), nil
		case 505, 509:
			return append([]string(nil), definition.WaiterSQL...), nil
		case 506, 510:
			return append([]string(nil), definition.HolderSQL...), nil
		case 507, 508:
			return nil, nil
		default:
			if catalogDefinition.Code >= 520 && catalogDefinition.Code <= 540 {
				return nil, nil
			}
		}
	}
	if code, ok := planChangeCodeForName(scenario); ok {
		definitions, err := PlanScenarioDefinitions(schema)
		if err != nil {
			return nil, err
		}
		for _, definition := range definitions {
			if definition.Code == code {
				return append([]string(nil), definition.Candidates...), nil
			}
		}
	}
	if definition, err := DefaultScenarioCatalog().Resolve(scenario); err == nil && definition.Code >= 621 && definition.Code <= 626 {
		statement, statementErr := hardParseLiteralSQL(definition.Code, schema, 42)
		if statementErr != nil {
			return nil, statementErr
		}
		return []string{statement}, nil
	}
	if definition, err := DefaultScenarioCatalog().Resolve(scenario); err == nil {
		if definition.Code == 201 || definition.Code == 202 {
			kind := workMemSort
			targetKB := runtime.Config.MemoryWorkloads.SortWorkMemKB
			if definition.Code == 202 {
				kind = workMemHash
				targetKB = runtime.Config.MemoryWorkloads.HashWorkMemKB
			}
			if targetKB <= 0 {
				targetKB = defaultWorkMemKB
			}
			statement, statementErr := workMemCursorSQL(
				kind, schema, initialWorkMemRange(targetKB, kind),
			)
			if statementErr != nil {
				return nil, statementErr
			}
			return []string{statement}, nil
		}
		if lifecycle, lifecycleErr := memoryLifecycleFor(definition.Code); lifecycleErr == nil {
			statements := make([]string, 0, len(lifecycle.AllocationCodes))
			for _, code := range lifecycle.AllocationCodes {
				workload, workloadErr := ResourceWorkloadFor(code, schema, runtime.Environment)
				if workloadErr != nil {
					return nil, workloadErr
				}
				statements = append(statements, workload.Statement)
			}
			return statements, nil
		}
		if workload, workloadErr := ResourceWorkloadFor(definition.Code, schema, runtime.Environment); workloadErr == nil {
			return []string{workload.Statement}, nil
		}
	}
	return nil, fmt.Errorf("unknown scenario %q", scenario)
}

func memoryObjectPlanStatements(
	schema string,
	includePlan bool,
	includeCursor bool,
) ([]string, error) {
	quoted, ok := quoteDatasetSchema(schema)
	if !ok {
		return nil, fmt.Errorf("unsafe memory preflight schema %q", schema)
	}
	fact := quoted + ".fact_sales"
	statements := make([]string, 0, 2)
	if includePlan {
		statements = append(statements,
			"SELECT sum(amount) FROM "+fact+" WHERE customer_id=0 AND id >= 0",
		)
	}
	if includeCursor {
		statements = append(statements,
			"SELECT id,payload FROM "+fact+" WHERE mod(id,97)=0",
		)
	}
	return statements, nil
}

func totalMemoryPlanStatements(runtime *Runtime) ([]string, error) {
	targetKB := runtime.Config.MemoryResources.TotalWorkMemKB
	if targetKB <= 0 {
		targetKB = defaultWorkMemKB
	}
	sortSQL, err := workMemCursorSQL(
		workMemSort,
		runtime.Config.Data.Schema,
		initialWorkMemRange(targetKB, workMemSort),
	)
	if err != nil {
		return nil, err
	}
	hashSQL, err := workMemCursorSQL(
		workMemHash,
		runtime.Config.Data.Schema,
		initialWorkMemRange(targetKB, workMemHash),
	)
	if err != nil {
		return nil, err
	}
	return []string{sortSQL, hashSQL}, nil
}
