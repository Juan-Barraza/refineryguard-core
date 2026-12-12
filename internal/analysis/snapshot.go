package analysis

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s Store) freeze(ctx context.Context, input Start) (snapshot, []byte, error) {
	result := snapshot{
		correlation: correlation{SchemaVersion: "1.0", Seed: *input.Seed, HorizonMonths: input.HorizonMonths,
			Iterations: input.Iterations, Mode: "operational"},
		Materials: []material{}, Orders: []order{}, Plans: []plan{},
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, nil, err
	}
	defer tx.Rollback(ctx)

	var asOf *time.Time
	err = tx.QueryRow(ctx, `
		SELECT gen_random_uuid()::text, GREATEST(
		    (SELECT max(as_of) FROM core.inventory_balances WHERE material_code = ANY($1)),
		    (SELECT max(valid_from) FROM core.stock_policies WHERE is_current AND material_code = ANY($1)))
	`, input.MaterialCodes).Scan(&result.RunID, &asOf)
	if err != nil {
		return result, nil, err
	}
	if asOf == nil {
		return result, nil, fmt.Errorf("%w: no hay corte operativo para los materiales", ErrInvalid)
	}
	result.AsOf = asOf.Format(time.DateOnly)
	if err := loadMaterials(ctx, tx, &result, input.MaterialCodes, *asOf); err != nil {
		return result, nil, err
	}
	openOrders, err := loadOrders(ctx, tx, &result, input.MaterialCodes, *asOf)
	if err != nil {
		return result, nil, err
	}
	if err := loadPlans(ctx, tx, &result, input.MaterialCodes, *asOf, openOrders); err != nil {
		return result, nil, err
	}

	if err := tx.QueryRow(ctx, `SELECT jsonb_object_agg(code, core.material_revision(code))
		FROM core.materials WHERE code=ANY($1)`, input.MaterialCodes).Scan(&result.ResourceState); err != nil {
		return result, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return result, nil, err
	}
	body, err := json.Marshal(result)
	if err != nil {
		return result, nil, err
	}
	result.Hash = digest(body)
	wire, err := json.Marshal(result)
	return result, wire, err
}

func loadMaterials(ctx context.Context, tx pgx.Tx, out *snapshot, codes []string, asOf time.Time) error {
	rows, err := tx.Query(ctx, `
		SELECT m.code, m.class, NULLIF(m.family, ''), m.supplier_id, m.is_new,
		       COALESCE(m.installed_quantity, 0)::text, m.nominal_lead_days,
		       p.horizon_years::text, b.qty::text, m.unit_cost_cop::text
		FROM core.materials m
		LEFT JOIN LATERAL (SELECT SUM(physical_qty) AS qty FROM core.inventory_balances WHERE material_code=m.code AND as_of <= $2) b ON true
		LEFT JOIN LATERAL (
		   SELECT horizon_years FROM core.stock_policies
		   WHERE material_code=m.code AND valid_from <= $2 AND (valid_to IS NULL OR valid_to >= $2)
		   ORDER BY valid_from DESC LIMIT 1
		) p ON true
		WHERE m.code = ANY($1) AND (m.registered_on IS NULL OR m.registered_on <= $2)
		ORDER BY m.code
	`, codes, asOf)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var m material
		var installed string
		var lead *int
		var years, stock *string
		if err := rows.Scan(&m.Code, &m.Class, &m.Family, &m.Supplier, &m.New, &installed, &lead, &years, &stock, &m.Cost); err != nil {
			return err
		}
		m.History = []month{}
		m.Years = 1
		if lead == nil || *lead < 0 || *lead > 3650 || stock == nil {
			return fmt.Errorf("%w: %s requiere stock y plazo nominal", ErrInvalid, m.Code)
		}
		m.LeadDays = *lead
		if m.Class != "D" && m.Class != "E" {
			if years == nil {
				return fmt.Errorf("%w: %s requiere una política vigente", ErrInvalid, m.Code)
			}
			yearsValue, err := whole(*years)
			if err != nil || (yearsValue != 1 && yearsValue != 2) {
				return fmt.Errorf("%w: horizonte de política de %s fuera de rango", ErrInvalid, m.Code)
			}
			m.Years = int(yearsValue)
		}
		if m.Installed, err = whole(installed); err != nil {
			return fmt.Errorf("%w: cantidad instalada de %s", ErrInvalid, m.Code)
		}
		if m.Stock, err = whole(*stock); err != nil {
			return fmt.Errorf("%w: stock físico de %s", ErrInvalid, m.Code)
		}
		if m.Cost != nil {
			cost, parseErr := strconv.ParseFloat(*m.Cost, 64)
			if parseErr != nil || cost < 0 || cost > float64(maxUnits) {
				return fmt.Errorf("%w: costo unitario de %s fuera de rango", ErrInvalid, m.Code)
			}
		}
		out.Materials = append(out.Materials, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(out.Materials) != len(codes) {
		return fmt.Errorf("%w: uno o más materiales no existen en el corte", ErrInvalid)
	}
	return loadHistory(ctx, tx, out, codes, asOf)
}

func loadHistory(ctx context.Context, tx pgx.Tx, out *snapshot, codes []string, asOf time.Time) error {
	last := time.Date(asOf.Year(), asOf.Month(), 1, 0, 0, 0, 0, time.UTC)
	if asOf.Day() != last.AddDate(0, 1, -1).Day() {
		last = last.AddDate(0, -1, 0)
	}
	first := last.AddDate(0, -35, 0)
	rows, err := tx.Query(ctx, `
		SELECT material_code, month, demand::text, consumption::text
		FROM core.monthly_history
		WHERE material_code = ANY($1) AND month BETWEEN $2 AND $3
		ORDER BY material_code, month
	`, codes, last.AddDate(0, -119, 0), last)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := make(map[string]*material, len(out.Materials))
	for i := range out.Materials {
		items[out.Materials[i].Code] = &out.Materials[i]
	}
	lastMonth, observed := make(map[string]time.Time), make(map[string]int)
	for rows.Next() {
		var code string
		var date time.Time
		var demand, consumption *string
		if err := rows.Scan(&code, &date, &demand, &consumption); err != nil {
			return err
		}
		m := items[code]
		if m.New || m.Class == "D" || m.Class == "E" {
			continue
		}
		prev := lastMonth[code]
		if demand == nil || (!prev.IsZero() && !prev.AddDate(0, 1, 0).Equal(date)) {
			return fmt.Errorf("%w: histórico incompleto de %s", ErrInvalid, code)
		}
		row := month{Month: date.Format(time.DateOnly)}
		if row.Demand, err = whole(*demand); err != nil {
			return fmt.Errorf("%w: demanda de %s", ErrInvalid, code)
		}
		if consumption != nil {
			n, err := whole(*consumption)
			if err != nil {
				return fmt.Errorf("%w: consumo de %s", ErrInvalid, code)
			}
			row.Consumption = &n
			if !date.Before(first) {
				m.Consumed36 += n
				observed[code]++
			}
		}
		m.History = append(m.History, row)
		lastMonth[code] = date
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range out.Materials {
		if !m.New && m.Class != "D" && m.Class != "E" && (observed[m.Code] != 36 || m.Consumed36 > maxUnits) {
			return fmt.Errorf("%w: %s requiere 36 meses cerrados de consumo válido", ErrInvalid, m.Code)
		}
	}
	return nil
}

func loadOrders(ctx context.Context, tx pgx.Tx, out *snapshot, codes []string, asOf time.Time) (map[string]bool, error) {
	rows, err := tx.Query(ctx, `
		SELECT o.id, i.material_code, o.supplier_id, o.issued_on,
		       CASE WHEN sum(i.quantity_ordered) = sum(COALESCE(r.qty,0)) THEN o.promised_on
		            ELSE COALESCE(max(revision.eta), o.promised_on) END,
		       max(r.last_received), sum(i.quantity_ordered)::text, sum(COALESCE(r.qty,0))::text
		FROM core.purchase_order_items i JOIN core.purchase_orders o ON o.id=i.purchase_order_id
		LEFT JOIN LATERAL (
		    SELECT sum(quantity) qty, max(received_on) last_received
		    FROM core.receipts WHERE purchase_order_id=o.id AND line_no=i.line_no AND received_on <= $2
		) r ON true
		LEFT JOIN LATERAL (
		    SELECT o.revised_eta AS eta FROM core.purchase_order_events e
		    WHERE e.purchase_order_id=o.id AND e.event_type='PROMISE_REVISED'
		      AND (e.occurred_at AT TIME ZONE 'America/Bogota')::date <= $2
		      AND e.payload->>'revised_eta'=o.revised_eta::text
		    LIMIT 1
		) revision ON true
		WHERE i.material_code = ANY($1) AND o.issued_on <= $2 AND o.status <> 'CANCELLED'
		GROUP BY o.id, i.material_code
		ORDER BY o.id, i.material_code
	`, codes, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	open := make(map[string]bool)
	for rows.Next() {
		var row order
		var id, ordered, received string
		var issued time.Time
		var promised, reception *time.Time
		if err := rows.Scan(&id, &row.Code, &row.Supplier, &issued, &promised, &reception, &ordered, &received); err != nil {
			return nil, err
		}
		total, errOrder := whole(ordered)
		done, errReceived := whole(received)
		if errOrder != nil || errReceived != nil || done > total || promised == nil || promised.Before(issued) {
			return nil, fmt.Errorf("%w: OC %s sin cantidad o promesa válida al corte", ErrInvalid, id)
		}
		row.ID = scopedID(id, row.Code)
		row.Issued, row.Promised = issued.Format(time.DateOnly), promised.Format(time.DateOnly)
		if done == total && reception != nil {
			arrived := reception.Format(time.DateOnly)
			row.Received, row.Quantity = &arrived, total
		} else {
			row.Quantity = total - done
			open[row.ID] = true
		}
		out.Orders = append(out.Orders, row)
	}
	slices.SortFunc(out.Orders, func(a, b order) int { return strings.Compare(a.ID, b.ID) })
	return open, rows.Err()
}

func loadPlans(ctx context.Context, tx pgx.Tx, out *snapshot, codes []string, asOf time.Time, open map[string]bool) error {
	rows, err := tx.Query(ctx, `
		SELECT p.id, i.material_code, i.quantity::text, p.needed_on,
		       COALESCE(p.cancelled_on <= $2, false),
		       ARRAY(SELECT DISTINCT oi.purchase_order_id FROM core.purchase_order_items oi
		             WHERE oi.material_code=i.material_code AND oi.plan_id=p.id)
		FROM core.plan_items i JOIN core.plans p ON p.id=i.plan_id
		WHERE i.material_code = ANY($1) AND p.planned_on <= $2
		  AND (p.executed_on IS NULL OR p.executed_on > $2)
	`, codes, asOf)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row plan
		var id, qty string
		var needed time.Time
		var orderIDs []string
		if err := rows.Scan(&id, &row.Code, &qty, &needed, &row.Cancelled, &orderIDs); err != nil {
			return err
		}
		row.ID, row.Needed = scopedID(id, row.Code), needed.Format(time.DateOnly)
		if row.Quantity, err = whole(qty); err != nil {
			return fmt.Errorf("%w: cantidad del plan %s", ErrInvalid, id)
		}
		for _, candidate := range orderIDs {
			orderID := scopedID(candidate, row.Code)
			if !open[orderID] {
				continue
			}
			if row.LinkedOrder != nil {
				row.LinkedOrder = nil
				break
			}
			row.LinkedOrder = &orderID
		}
		out.Plans = append(out.Plans, row)
	}
	slices.SortFunc(out.Plans, func(a, b plan) int { return strings.Compare(a.ID, b.ID) })
	return rows.Err()
}

func whole(value string) (int64, error) {
	integer, fraction, _ := strings.Cut(value, ".")
	n, err := strconv.ParseInt(integer, 10, 64)
	if err != nil || n < 0 || n > maxUnits || strings.Trim(fraction, "0") != "" {
		return 0, ErrInvalid
	}
	return n, nil
}
