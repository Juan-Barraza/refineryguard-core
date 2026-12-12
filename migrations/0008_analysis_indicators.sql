BEGIN;
CREATE FUNCTION core.simulation_scenario(v jsonb) RETURNS jsonb LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE WHEN jsonb_typeof(v)='object' THEN jsonb_build_object(
    'policy',jsonb_build_object('pp',v#>'{policy,pp}','sm',v#>'{policy,sm}'),
    'metrics',jsonb_build_object('service',jsonb_build_object('p10',v#>'{metrics,service,p10}','p50',v#>'{metrics,service,p50}','p90',v#>'{metrics,service,p90}'),
     'shortage_months',jsonb_build_object('p10',v#>'{metrics,shortage_months,p10}','p50',v#>'{metrics,shortage_months,p50}','p90',v#>'{metrics,shortage_months,p90}'),
     'avg_stock',jsonb_build_object('p10',v#>'{metrics,avg_stock,p10}','p50',v#>'{metrics,avg_stock,p50}','p90',v#>'{metrics,avg_stock,p90}'),
     'inventory_value',jsonb_build_object('p10',v#>'{metrics,inventory_value,p10}','p50',v#>'{metrics,inventory_value,p50}','p90',v#>'{metrics,inventory_value,p90}'),
     'orders',jsonb_build_object('p10',v#>'{metrics,orders,p10}','p50',v#>'{metrics,orders,p50}','p90',v#>'{metrics,orders,p90}'),
     'cost',jsonb_build_object('p10',v#>'{metrics,cost,p10}','p50',v#>'{metrics,cost,p50}','p90',v#>'{metrics,cost,p90}'))
  ) END
$$;

CREATE FUNCTION core.analysis_indicators(v jsonb) RETURNS jsonb LANGUAGE sql IMMUTABLE AS $$
  SELECT jsonb_build_object(
    'material_code',v->'code',
    'forecast',CASE WHEN jsonb_typeof(v->'forecast')='object' THEN jsonb_build_object('method',v->'forecast'->'method','monthly_mean',v->'forecast'->'monthly_mean','mae',v->'forecast'->'mae','state',v->'forecast'->'state','training_through',NULL) END,
    'risk',CASE WHEN jsonb_typeof(v->'risk')='object' THEN jsonb_build_object('p',v->'risk'->'p','first_window',v->'risk'->'first_window','horizon_months',v->'risk'->'horizon_months','lead_p50',v->'risk'->'lead_p50','lead_p90',v->'risk'->'lead_p90','lead_n',v->'risk'->'lead_n','lead_level',v->'risk'->'lead_level','on_time_rate',v->'risk'->'on_time_rate','median_delay_days',v->'risk'->'median_delay_days','warnings',v->'risk'->'warnings') END,
    'simulation',CASE WHEN jsonb_typeof(v->'simulation')='object' THEN jsonb_build_object('reference',core.simulation_scenario(v->'simulation'->'reference'),'p90',core.simulation_scenario(v->'simulation'->'p90'),'optimized',core.simulation_scenario(v->'simulation'->'optimized'),
      'feasible',v#>'{simulation,feasible}') END
  )
$$;

CREATE INDEX analysis_jobs_success_owner ON core.analysis_jobs(created_by,as_of DESC,created_at DESC,id DESC)
WHERE status='SUCCEEDED';

INSERT INTO core.schema_migrations(version,description) VALUES ('0008','Public analysis indicators');
COMMIT;
