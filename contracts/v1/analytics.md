# Demand Analysis API: analytics and assistant

Private analytics service for spare-parts inventory. It receives a versioned snapshot of materials,
purchase orders and maintenance plans, and returns explainable numeric recommendations: what to
order, how much, when, and how risky it is not to. It also exposes a small assistant that explains
results that were already computed.

It never reads a database and never changes anything. The Core application authenticates users,
loads the data, calls this service, and stores the results.

> **Status:** hackathon prototype. Costs, service targets and internal approval/receipt days are
> **assumptions** (configurable), not measured values. Results are estimates under those assumptions
> and any proposal that changes the reference policy of a class A or B material is flagged
> `requires_technical`.

## How it works

```
Core ──POST /internal/v1/analyze──► reference policy ─► forecast ─► Monte Carlo simulation
                                       (PP, SM, qty)     (selected     (stock, dated orders,
                                                         on dev data)   shortage probability)
                                                              │
                                        policy search ◄───────┘      supply risk + D/E plans
                                        (keeps the reference;                  │
                                         respects service targets)             ▼
                                                              action, priority, reason codes

Core ──POST /internal/v1/assistant──► guards ─► explanation (offline stub, or Gemini when enabled)
```

1. **Reference policy** (`app/reference.py`). For classes A, B and C: annual consumption rate (RCA)
   from 36-month consumption and installed quantity, `PP = max(1, ceil(RCA * lead / 360))`,
   `SM = max(PP, ceil(RCA * years))`, position = stock + open orders, and the suggested quantity is
   `max(0, SM - position)` only when position <= PP. Classes D and E have no PP/SM and return no policy.
   New items without history use `RCA = installed * 0.10`. Zero observed demand never lowers protection.
2. **Forecasting** (`app/forecasting/`). Baseline (last 12 months), simple exponential smoothing,
   Croston, SBA and TSB for intermittent demand, plus ADI/CV² classification. The method is selected
   **only on development windows**, never on the test period, and the baseline is always reported.
   States: `OK`, `ZERO_OBSERVED`, `NEW_CODE`, `INSUFFICIENT`.
3. **Simulation** (`app/simulation/`). Monthly stock model with open orders by arrival month, no
   backorders, and shortage recorded when demand is not met. Seeded Monte Carlo (default 300
   iterations, seed 42) with bootstrapped demand months and common random numbers for lead times, so
   policies are compared under the same scenarios.
4. **Supply risk** (`app/supply_risk/`). Lead-time profile from received orders only (nothing after
   the cutoff): supplier + material when there are at least 10 receipts, then family, then global,
   with P50/P90. Shortage probability uses dated receipts, so stock 0 with an order of 3 arriving in
   month 3 and demand in month 1 is flagged even though the position is 3. Plans for classes D and E
   reserve stock and receipts by date without double use; cancelling a plan frees its reservation and
   recommends reviewing the linked order instead of cancelling it.
5. **Policy search** (`app/optimization/`). Candidates vary horizon (1 or 2 years), lead-time
   percentile (P50 to P95) and extra protection (0 to 3 units). It keeps the reference, never lowers
   A/B protection automatically, rejects candidates that miss the service constraint and, if none is
   feasible, returns the trade-off.
6. **Assistant** (`app/assistant/`). Answers in Spanish from structured evidence only, cites valid
   `evidence_id` values, rejects invented numbers and instructions to act, and treats user text as
   untrusted.

## Endpoints

| Method and path | Purpose |
|---|---|
| `GET /healthz`, `GET /readyz` | Liveness and readiness |
| `POST /internal/v1/analyze` | Run the analysis for one snapshot |
| `POST /internal/v1/assistant` | Explain computed results |

Both `POST` endpoints require `Authorization: Bearer <ANALYTICS_TOKEN>`. Invalid schemas return 422,
a missing or wrong token returns 401, and an unavailable language-model provider returns 503 so the
caller can show its deterministic explanation instead.

### Reference

All bodies below are real input and output from running the service on **invented** data (the
`simulation` block is shortened with `...`). Money values are strings so no precision is lost.

#### `GET /healthz` and `GET /readyz`

No authentication. Both return `200`:

```json
{ "status": "ok" }
```
```json
{ "status": "ready" }
```

#### `POST /internal/v1/analyze`

Request:

```json
{
  "schema_version": "1.0",
  "run_id": "run-001",
  "as_of": "2027-05-01",
  "seed": 42,
  "horizon_months": 3,
  "iterations": 20,
  "mode": "operational",
  "snapshot_hash": "demo-snapshot-001",
  "costs": { "order_cost": "250000", "service_targets": { "B": 0.95 } },
  "materials": [
    {
      "code": "PART-B", "material_class": "B", "family": "fittings", "supplier": "SUP-1",
      "installed": 10, "consumed36": 0, "lead_days": 90, "stock": 0, "unit_cost": "120000",
      "history": [
        { "month": "2027-03-01", "demand": 1, "consumption": 0 },
        { "month": "2027-04-01", "demand": 1, "consumption": 0 }
      ]
    },
    { "code": "PART-D", "material_class": "D", "lead_days": 60, "stock": 2, "unit_cost": "500000" }
  ],
  "orders": [
    {
      "order_id": "PO-1", "material_code": "PART-B", "supplier": "SUP-1",
      "issued_on": "2027-04-01", "promised_on": "2027-07-15", "quantity": 3
    }
  ],
  "plans": [
    { "plan_id": "PL-1", "material_code": "PART-D", "quantity": 5, "needed_on": "2027-08-31" }
  ]
}
```

| Field | Notes |
|---|---|
| `schema_version` | Required, must be `"1.0"` |
| `run_id`, `snapshot_hash` | Required identifiers, echoed back in the response |
| `as_of` | Snapshot date; history after it is rejected |
| `seed`, `iterations`, `horizon_months` | Default 42, 300 and 12 (max 1000 iterations, 24 months) |
| `costs` | Optional overrides of the cost assumptions and per-class `service_targets` |
| `materials[].material_class` | `A`, `B`, `C` (stocked, have PP/SM) or `D`, `E` (plan-driven) |
| `materials[].new` | `true` for items without history |
| `materials[].history[].demand` | Requested demand, used for forecasting; `consumption` is optional |
| `orders[].received_on` | Omit for open orders; received orders feed the lead-time profile |
| `plans[]` | Maintenance plans for D and E; `cancelled` and `linked_order_id` are optional |
| `approval_days`, `receipt_days` | Assumed internal SLAs (defaults 15 and 5) |

Unknown fields, duplicate codes, orders or plans that point to an unknown material, and incoherent
dates are rejected with `422`.

Response `200`:

```json
{
  "schema_version": "1.0",
  "run_id": "run-001",
  "as_of": "2027-05-01",
  "seed": 42,
  "horizon_months": 3,
  "iterations": 20,
  "mode": "operational",
  "snapshot_hash": "demo-snapshot-001",
  "results": [
    {
      "code": "PART-B",
      "forecast": {
        "method": "baseline", "monthly_mean": 1.0, "mae": null,
        "baseline_score": null, "state": "INSUFFICIENT"
      },
      "risk": {
        "p": 1.0, "first_window": 1, "horizon_months": 3,
        "lead_p50": null, "lead_p90": null, "lead_n": 0, "lead_level": "unavailable",
        "on_time_rate": null, "median_delay_days": null, "warnings": ["NO_LEAD_PROFILE"]
      },
      "reference": { "pp": 1, "sm": 2, "qty": 0 },
      "proposal": { "pp": 1, "sm": 2, "qty": 0 },
      "action": "EXPEDITE",
      "due_on": "2027-05-01",
      "priority": "HIGH",
      "reason_codes": ["POSITION_ABOVE_PP", "PROJECTED_SHORTAGE", "OPEN_ORDER_LATE", "NO_FEASIBLE_POLICY"],
      "requires_technical": false,
      "simulation": {
        "reference": {
          "policy": { "pp": 1, "sm": 2 },
          "metrics": {
            "service": { "p10": 0.33, "p50": 0.33, "p90": 0.33 },
            "shortage_months": { "p10": 2.0, "p50": 2.0, "p90": 2.0 },
            "...": "avg_stock, inventory_value, orders and cost use the same p10/p50/p90 shape",
            "min_stock": 0,
            "iterations": 20
          },
          "settings": null
        },
        "p90": "... same shape as reference",
        "optimized": "... same shape as reference",
        "frontier": ["... evaluated candidates that stay eligible"],
        "feasible": false,
        "tradeoff": "... best-service candidate when none meets the target",
        "service_target": 0.95,
        "requires_technical": false,
        "warnings": ["NO_FEASIBLE_POLICY"]
      },
      "plan_actions": []
    },
    {
      "code": "PART-D",
      "forecast": null, "risk": null, "reference": null, "proposal": null,
      "action": "REVIEW_PLAN",
      "due_on": "2027-06-12",
      "priority": "MEDIUM",
      "reason_codes": ["PLAN_GAP"],
      "requires_technical": false,
      "simulation": null,
      "plan_actions": [
        {
          "plan_id": "PL-1", "action": "ORDER", "qty": 3, "due_on": "2027-06-12",
          "stock_reserved": 2, "receipts_reserved": 0, "linked_order_id": null
        }
      ]
    }
  ]
}
```

How to read it:

- `action` is one of `EXPEDITE`, `BUY`, `REVIEW_POLICY`, `REVIEW_PLAN`, `NONE`; `priority` is `HIGH`,
  `MEDIUM` or `LOW`; `due_on` is the date the action should happen by.
- `reference` is the original policy and `proposal` is the one the analysis suggests. With
  `requires_technical: true` a person must review it before anyone applies a changed A/B policy.
- `risk.p` is the share of simulated trajectories with at least one shortage and `first_window` the
  first month where it happens. In the example, the position is 3 (stock 0 plus an order of 3), but
  the late order arrives after the first demand, so the risk is 1.0.
- `forecast.state` is `OK`, `ZERO_OBSERVED`, `NEW_CODE` or `INSUFFICIENT`; `mae` is `null` when no
  evaluation applies.
- D and E materials have no forecast, risk or policy. Their `plan_actions` use `ORDER`, `ESCALATE` or
  `REVIEW_LINKED_ORDER`. Here the plan needs 5 units and 2 are in stock, so 3 must be ordered by
  2027-06-12, which is the need date minus lead time and the assumed approval and receipt days (80 days).
- `reason_codes` come from a fixed list; the same codes are accepted as assistant evidence.

Errors:

```json
{ "detail": "Invalid bearer token." }
```
returned with `401` when the token is missing or wrong.

```json
{ "detail": [ { "type": "literal_error", "loc": ["body", "schema_version"],
                "msg": "Input should be '1.0'", "input": "2.0", "ctx": { "expected": "'1.0'" } } ] }
```
returned with `422` when the body does not match the schema (this example sent `"schema_version": "2.0"`).

#### `POST /internal/v1/assistant`

Request:

```json
{
  "schema_version": "1.0",
  "request_id": "chat-001",
  "question": "Por que hay que apurar PART-B?",
  "source": "demo",
  "context": [
    {
      "evidence_id": "policy:PART-B:v1",
      "code": "PART-B",
      "stock": 0, "pp": 1, "sm": 3, "qty": 0,
      "p_shortage": 1.0,
      "reason_codes": ["OPEN_ORDER_LATE", "PROJECTED_SHORTAGE"],
      "source": "demo"
    }
  ]
}
```

| Field | Notes |
|---|---|
| `question` | 1 to 1000 characters; treated as untrusted text |
| `context` | 1 to 16 evidence items; `evidence_id` allows letters, digits and `_ . : -` |
| `source` | `unknown` (default), `demo`, `invented` or `challenge`. Only `demo` and `invented` can reach the real model |

Response `200` (this one came from the offline client, which builds the answer from the evidence):

```json
{
  "request_id": "chat-001",
  "answer": "La recepción prevista puede llegar después del faltante. La proyección indica riesgo de faltante. Stock: 0. Punto de pedido: 1. Stock máximo: 3. Cantidad calculada: 0. Probabilidad de faltante: 1.0. Se recomienda una revisión humana.",
  "evidence_ids": ["policy:PART-B:v1"],
  "warnings": []
}
```

`warnings` can contain `LLM_RATE_LIMIT` when the provider was rate limited and the offline answer was
used instead. Errors: `401` for a bad token, `422` when the schema or the evidence is invalid or the
guards reject the content, and `503` with `{ "detail": "Explanation service unavailable." }` when the
language-model provider fails; in that case the caller should show its own deterministic explanation.
