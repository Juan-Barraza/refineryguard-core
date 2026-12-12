DO $$
DECLARE
  evidence jsonb;
BEGIN
  evidence := core.analysis_indicators('{"code":"A","forecast":{"method":"baseline","monthly_mean":1.5},
    "risk":{"p":0.42},"simulation":{"reference":{"metrics":{"cost":{"p50":15000}}},
    "optimized":{"metrics":{"service":{"p90":0.99}}},"feasible":true},"internal":"private"}'::jsonb);
  IF evidence->>'material_code' IS DISTINCT FROM 'A'
     OR evidence#>>'{forecast,monthly_mean}' IS DISTINCT FROM '1.5'
     OR evidence#>>'{risk,p}' IS DISTINCT FROM '0.42'
     OR evidence#>>'{simulation,reference,metrics,cost,p50}' IS DISTINCT FROM '15000'
     OR evidence#>>'{simulation,optimized,metrics,service,p90}' IS DISTINCT FROM '0.99'
     OR evidence ? 'internal'
     OR core.analysis_indicators('{"code":"D","forecast":null}'::jsonb)->'forecast' IS DISTINCT FROM 'null'::jsonb
  THEN
    RAISE EXCEPTION 'Invalid analysis projection: %', evidence;
  END IF;
END
$$;
