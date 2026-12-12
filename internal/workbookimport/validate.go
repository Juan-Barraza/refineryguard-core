package workbookimport

import (
	"fmt"
	"math/big"
	"strings"
	"time"
)

func addUnique(keys map[string]record, key string, row record) error {
	if prev, ok := keys[key]; ok {
		return row.err("clave duplicada (primera aparición en %s)", prev.text("source_row"))
	}
	keys[key] = row
	return nil
}

func pair(a, b string) string { return a + "\x00" + b }

func validate(w workbook, partial bool) (int, error) {
	materials := map[string]record{}
	for _, row := range w.Materials {
		if err := addUnique(materials, row.text("code"), row); err != nil {
			return 0, err
		}
		class := strings.ToUpper(row.text("class"))
		if class == "" || len(class) != 1 || !strings.Contains("ABCDE", class) {
			return 0, row.err("clase debe ser A, B, C, D o E")
		}
		row["class"] = class
		if len([]rune(row.text("unit"))) > 40 {
			return 0, row.err("unidad supera 40 caracteres")
		}
		kind := first(row.text("is_new"), row.text("code_type"))
		switch normalize(kind) {
		case "1", "true", "si", "nuevo", "new", "nueva", "nuevo_codigo", "codigo_nuevo":
			row["is_new"] = true
		case "0", "false", "no", "existente", "existing", "antiguo", "regular":
			row["is_new"] = false
		default:
			return 0, row.err("indica si el código es nuevo mediante es_nuevo o tipo_codigo")
		}
		if row["nominal_lead_days"] != nil && row.integer("nominal_lead_days") == 0 {
			return 0, row.err("plazo nominal debe ser positivo")
		}

		if date := row.text("registered_on"); date > cutoff && !(row["is_new"] == true && date == policyStart) {
			return 0, row.err("fecha de alta posterior al corte salvo código nuevo de la revisión %s", policyStart)
		}
		if isStocked(class) && row["installed_quantity"] == nil {
			return 0, row.err("cantidad instalada obligatoria para A/B/C")
		}
	}

	planRows := map[string]record{}
	planHeaders := map[string]record{}
	for _, row := range w.Plans {
		code, id := row.text("material_code"), row.text("id")
		if _, ok := materials[code]; !ok {
			return 0, row.err("material de plan no está en Catalogo")
		}
		if err := addUnique(planRows, pair(id, code), row); err != nil {
			return 0, err
		}
		state, ok := planStatus[normalize(row.text("status"))]
		if !ok {
			return 0, row.err("estado de plan no reconocido")
		}
		row["status"] = state
		planned, needed := row.text("planned_on"), row.text("needed_on")
		executed, cancelled := row.text("executed_on"), row.text("cancelled_on")
		if row.num("quantity").Sign() <= 0 || planned > cutoff || needed < planned {
			return 0, row.err("cantidad o fechas de plan inválidas")
		}
		if (state == "EXECUTED") != (executed != "") || (state == "CANCELLED") != (cancelled != "") ||
			(executed != "" && (executed < planned || executed > cutoff)) ||
			(cancelled != "" && (cancelled < planned || cancelled > cutoff)) {
			return 0, row.err("estado y fechas de ejecución o cancelación no concuerdan con el corte")
		}
		if err := consistentHeader(planHeaders, id, row, "planned_on", "needed_on", "status", "executed_on", "cancelled_on", "plan_type"); err != nil {
			return 0, err
		}
	}

	open := map[string]*big.Rat{}
	orderRows := map[string]record{}
	orderHeaders := map[string]record{}
	orderTotals := map[string][2]*big.Rat{}
	for _, row := range w.Orders {
		code, id := row.text("material_code"), row.text("id")
		if _, ok := materials[code]; !ok {
			return 0, row.err("material de OC no está en Catalogo")
		}
		lineKey := "material:" + code
		if line := row.text("line"); line != "" {
			if len(line) > 80 {
				return 0, row.err("identificador de línea supera 80 caracteres")
			}
			lineKey = "line:" + line
		}
		row["workbook_line_key"] = lineKey
		if err := addUnique(orderRows, pair(id, lineKey), row); err != nil {
			return 0, err
		}
		if plan := row.text("plan_id"); plan != "" && planRows[pair(plan, code)] == nil {
			return 0, row.err("la combinación del plan y material no está en Planes")
		}
		state, ok := orderStatus[normalize(row.text("status"))]
		if !ok {
			return 0, row.err("estado de OC no reconocido")
		}
		row["status"] = state
		if err := consistentHeader(orderHeaders, id, row, "supplier_id", "issued_on", "promised_on", "status", "origin"); err != nil {
			return 0, err
		}
		ordered, received := row.num("quantity_ordered"), row.num("quantity_received")
		if ordered.Sign() <= 0 || received.Cmp(ordered) > 0 {
			return 0, row.err("cantidades ordenada y recibida incoherentes")
		}
		issued, promised, receivedOn := row.text("issued_on"), row.text("promised_on"), row.text("received_on")
		if issued > cutoff || (promised != "" && promised < issued) ||
			(received.Sign() > 0) != (receivedOn != "") ||
			(receivedOn != "" && (receivedOn < issued || receivedOn > cutoff)) {
			return 0, row.err("fechas de OC o recepción incoherentes con el corte")
		}
		if receivedOn != "" {
			before, _ := time.Parse(time.DateOnly, issued)
			after, _ := time.Parse(time.DateOnly, receivedOn)
			lead := int(after.Sub(before).Hours() / 24)
			if row["actual_lead_days"] != nil && row.integer("actual_lead_days") != lead {
				return 0, row.err("lead real no concuerda con fechas de emisión y recepción")
			}
			row["actual_lead_days"] = lead
		} else if row["actual_lead_days"] != nil {
			return 0, row.err("lead real requiere recepción")
		}
		totals, ok := orderTotals[id]
		if !ok {
			totals = [2]*big.Rat{new(big.Rat), new(big.Rat)}
		}
		totals[0].Add(totals[0], ordered)
		totals[1].Add(totals[1], received)
		orderTotals[id] = totals
		if state == "OPEN" || state == "PARTIALLY_RECEIVED" {
			addNumber(open, code, new(big.Rat).Sub(ordered, received))
		}
	}
	for _, row := range w.Orders {
		state := row.text("status")
		total := orderTotals[row.text("id")]
		if (state == "OPEN" && total[1].Sign() != 0) ||
			(state == "PARTIALLY_RECEIVED" && (total[1].Sign() == 0 || total[0].Cmp(total[1]) <= 0)) ||
			(state == "RECEIVED" && total[0].Cmp(total[1]) != 0) {
			return 0, row.err("estado de OC no concuerda con totales")
		}
	}

	monthEnd := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	monthStart := monthEnd.AddDate(0, -59, 0).Format(time.DateOnly)
	windowStart := monthEnd.AddDate(0, -35, 0).Format(time.DateOnly)
	months := map[string]record{}
	historyCount := map[string]int{}
	closingAtCutoff := map[string]record{}
	consumption := map[string]*big.Rat{}
	for _, row := range w.History {
		code, month := row.text("material_code"), row.text("month")
		m := materials[code]
		if m == nil {
			return 0, row.err("material de histórico no está en Catalogo")
		}
		if m["is_new"] == true || month < monthStart || month > monthEnd.Format(time.DateOnly) {
			return 0, row.err("material nuevo o mes fuera de la ventana histórica")
		}
		if err := addUnique(months, pair(code, month), row); err != nil {
			return 0, err
		}
		historyCount[code]++
		if month == monthEnd.Format(time.DateOnly) {
			closingAtCutoff[code] = row
		}
		if !isStocked(m.text("class")) && (row["pp"] != nil || row["sm"] != nil) {
			return 0, row.err("D/E no debe tener PP/SM históricos")
		}
		if isStocked(m.text("class")) && (row.integer("pp") < 1 || row.integer("sm") < row.integer("pp")) {
			return 0, row.err("PP/SM históricos inválidos para A/B/C")
		}
		if row.num("shortage").Cmp(new(big.Rat).Sub(row.num("demand"), row.num("consumption"))) != 0 {
			return 0, row.err("faltante debe ser demanda menos consumo")
		}
		available := new(big.Rat).Add(row.num("opening_stock"), row.num("receipts"))
		if row.num("closing_stock").Cmp(available.Sub(available, row.num("consumption"))) != 0 {
			return 0, row.err("stock final debe ser stock inicial más entradas menos consumo")
		}
		if month >= windowStart {
			addNumber(consumption, code, row.num("consumption"))
		}
	}
	if !partial {
		existing := 0
		for _, m := range w.Materials {
			if m["is_new"] == false {
				existing++
				if historyCount[m.text("code")] != 60 {
					return 0, m.err("un material existente debe tener los 60 meses")
				}
			}
		}
		if existing != 90 {
			return 0, fmt.Errorf("Catalogo debe contener 90 existentes y 10 nuevos")
		}
	}

	parameters := map[string]record{}
	validated := 0
	for _, row := range w.Parameters {
		code := row.text("material_code")
		m := materials[code]
		if m == nil {
			return 0, row.err("material de parámetros no está en Catalogo")
		}
		if err := addUnique(parameters, code, row); err != nil {
			return 0, err
		}
		if date := row.text("valid_from"); date != "" && date != policyStart {
			return 0, row.err("la vigencia debe ser %s", policyStart)
		}

		periodConsumption, transit := numberAt(consumption, code), numberAt(open, code)
		if err := reconcileParameters(row, m, closingAtCutoff[code], periodConsumption, transit); err != nil {
			return 0, err
		}
		if !isStocked(m.text("class")) {
			class := m.text("class")
			for _, field := range []string{"rca", "theoretical_pp", "pp", "sm", "horizon_years", "suggested_qty"} {
				if row[field] != nil {
					return 0, row.err("la clase %s no admite %s", class, field)
				}
			}
			continue
		}
		if err := validatePolicy(m, row, periodConsumption, transit); err != nil {
			return 0, err
		}
		validated++
	}
	for _, row := range w.Materials {
		if parameters[row.text("code")] == nil {
			return 0, row.err("falta fila en Parametros")
		}
	}
	if !partial && validated != 70 {
		return 0, fmt.Errorf("se esperaban 70 políticas A/B/C, se verificaron %d", validated)
	}
	return validated, nil
}

func isStocked(class string) bool { return class == "A" || class == "B" || class == "C" }

func reconcileParameters(row, material, lastMonth record, consumption, transit *big.Rat) error {
	if class := row.text("material_class"); class != "" && !strings.EqualFold(class, material.text("class")) {
		return row.err("la clase no coincide con Catalogo")
	}
	if row["reported_installed"] != nil && (material["installed_quantity"] == nil || row.num("reported_installed").Cmp(material.num("installed_quantity")) != 0) {
		return row.err("cantidad instalada no coincide con Catalogo")
	}
	if row["reported_lead"] != nil && row.integer("reported_lead") != material.integer("nominal_lead_days") {
		return row.err("plazo nominal no coincide con Catalogo")
	}
	if lastMonth != nil && lastMonth.num("closing_stock").Cmp(row.num("physical_qty")) != 0 {
		return row.err("stock físico no coincide con el cierre de noviembre")
	}
	if material["is_new"] == true && (row.num("physical_qty").Sign() != 0 || transit.Sign() != 0) {
		return row.err("un código nuevo de la revisión debe empezar sin stock ni tránsito")
	}
	comparisons := []struct {
		field    string
		expected *big.Rat
	}{
		{"consumption_36m", consumption},
		{"reported_transit", transit},
		{"reported_position", new(big.Rat).Add(row.num("physical_qty"), transit)},
		{"reported_stock_value", new(big.Rat).Mul(row.num("physical_qty"), material.num("unit_cost_cop"))},
	}
	for _, check := range comparisons {
		if row[check.field] != nil && row.num(check.field).Cmp(check.expected) != 0 {
			return row.err("%s no concilia con los datos fuente (esperado %s)", check.field, check.expected.FloatString(6))
		}
	}
	return nil
}

func validatePolicy(m, row record, consumption, inTransit *big.Rat) error {
	for _, name := range []string{"rca", "theoretical_pp", "pp", "sm", "horizon_years", "suggested_qty"} {
		if row[name] == nil {
			return row.err("%s es obligatorio para A/B/C", name)
		}
	}
	lead, pp, sm := m.integer("nominal_lead_days"), row.integer("pp"), row.integer("sm")
	horizon := row.num("horizon_years")
	if lead <= 0 || pp < 1 || sm < pp ||
		(horizon.Cmp(big.NewRat(1, 1)) != 0 && horizon.Cmp(big.NewRat(2, 1)) != 0) {
		return row.err("plazo, PP operativo, SM u horizonte inválidos")
	}
	installed := m.num("installed_quantity")
	rca := new(big.Rat).Quo(consumption, big.NewRat(3, 1))
	floor := new(big.Rat).Mul(installed, big.NewRat(1, 5))
	if m["is_new"] == true {
		rca.Mul(installed, big.NewRat(1, 10))
	} else if m.text("class") == "C" {
		if rca.Sign() == 0 {
			rca.Set(floor)
		}
	} else if rca.Cmp(floor) < 0 {
		rca.Set(floor)
	}
	theoretical := new(big.Rat).Mul(rca, big.NewRat(int64(lead), 360))
	expectedPP := ceilAtLeastOne(theoretical)
	expectedSM := ceilAtLeastOne(new(big.Rat).Mul(rca, horizon))
	if expectedPP.Cmp(expectedSM) > 0 {
		expectedSM.Set(expectedPP)
	}
	if row.num("theoretical_pp").FloatString(6) != theoretical.FloatString(6) ||
		big.NewInt(int64(pp)).Cmp(expectedPP) != 0 ||
		big.NewInt(int64(sm)).Cmp(expectedSM) != 0 ||
		row.num("rca").FloatString(6) != rca.FloatString(6) {
		return row.err("DATA-02: RCA/PP teórico/PP operativo/SM no coinciden (esperados %s/%s/%s/%s)", rca.FloatString(6), theoretical.FloatString(6), expectedPP, expectedSM)
	}
	position := new(big.Rat).Add(row.num("physical_qty"), inTransit)
	qty := new(big.Rat)
	if position.Cmp(big.NewRat(int64(pp), 1)) <= 0 {
		qty.Sub(big.NewRat(int64(sm), 1), position)
	}
	if qty.Cmp(row.num("suggested_qty")) != 0 {
		return row.err("DATA-02: cantidad sugerida no coincide (esperada %s)", qty.FloatString(6))
	}
	return nil
}

func ceilAtLeastOne(r *big.Rat) *big.Int {
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(r.Num(), r.Denom(), rem)
	if rem.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if q.Sign() == 0 {
		q.SetInt64(1)
	}
	return q
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func consistentHeader(headers map[string]record, key string, row record, fields ...string) error {
	if previous := headers[key]; previous != nil {
		for _, f := range fields {
			if previous.text(f) != row.text(f) {
				return row.err("%s difiere de la cabecera en %s", f, previous.text("source_row"))
			}
		}
	} else {
		headers[key] = row
	}
	return nil
}

func numberAt(m map[string]*big.Rat, key string) *big.Rat {
	if value := m[key]; value != nil {
		return value
	}
	return new(big.Rat)
}

func addNumber(m map[string]*big.Rat, key string, value *big.Rat) {
	m[key] = new(big.Rat).Add(numberAt(m, key), value)
}

var orderStatus = map[string]string{
	"open": "OPEN", "abierta": "OPEN", "abierto": "OPEN", "pendiente": "OPEN",
	"partially_received": "PARTIALLY_RECEIVED", "parcial": "PARTIALLY_RECEIVED", "parcialmente_recibida": "PARTIALLY_RECEIVED",
	"received": "RECEIVED", "recibida": "RECEIVED", "recibido": "RECEIVED",
	"cancelled": "CANCELLED", "cancelada": "CANCELLED", "cancelado": "CANCELLED",
}
var planStatus = map[string]string{
	"active": "ACTIVE", "activo": "ACTIVE", "activa": "ACTIVE", "planificado": "ACTIVE", "programado": "ACTIVE", "pendiente": "ACTIVE",
	"executed": "EXECUTED", "ejecutado": "EXECUTED", "ejecutada": "EXECUTED",
	"cancelled": "CANCELLED", "cancelado": "CANCELLED", "cancelada": "CANCELLED",
}
