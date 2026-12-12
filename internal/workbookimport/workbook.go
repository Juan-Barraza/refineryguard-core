package workbookimport

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/xuri/excelize/v2"
)

const (
	cutoff      = "2026-11-30"
	policyStart = "2026-12-01"
)

type record map[string]any

type sheetMapping struct {
	Name      string            `json:"name"`
	HeaderRow int               `json:"header_row"`
	Columns   map[string]string `json:"columns"`
}

type field struct {
	name     string
	kind     string
	required bool
}

type sheetSpec struct {
	key    string
	count  int
	fields []field
}

type workbook struct {
	Materials  []record `json:"materials"`
	Parameters []record `json:"parameters"`
	History    []record `json:"history"`
	Orders     []record `json:"orders"`
	Plans      []record `json:"plans"`
}

func (w workbook) counts() map[string]int {
	return map[string]int{"Catalogo": len(w.Materials), "Parametros": len(w.Parameters), "Historico_mensual": len(w.History), "Compras": len(w.Orders), "Planes": len(w.Plans)}
}

func fields(kind string, required bool, names string) []field {
	var out []field
	for _, name := range strings.Fields(names) {
		out = append(out, field{name, kind, required})
	}
	return out
}

func join(groups ...[]field) []field {
	var out []field
	for _, group := range groups {
		out = append(out, group...)
	}
	return out
}

var specs = []sheetSpec{
	{"Catalogo", 100, join(
		fields("id", true, "code"), fields("id", false, "supplier_id qualified_supplier_id"),
		fields("text", true, "description unit class"),
		fields("text", false, "part_number brand family equipment_code equipment_type code_type is_new supplier_name"),
		fields("date", false, "registered_on"), fields("num", false, "installed_quantity unit_cost_cop"), fields("int", false, "nominal_lead_days"),
	)},
	{"Parametros", 100, join(
		fields("id", true, "material_code"), fields("num", true, "physical_qty"),
		fields("rate", false, "rca theoretical_pp"),
		fields("num", false, "horizon_years suggested_qty consumption_36m reported_transit reported_position reported_installed reported_stock_value"),
		fields("int", false, "pp sm reported_lead"), fields("date", false, "valid_from"), fields("text", false, "material_class"),
	)},
	{"Historico_mensual", 5400, join(
		fields("id", true, "material_code"), fields("month", true, "month"),
		fields("num", true, "opening_stock closing_stock receipts demand consumption shortage in_transit"), fields("int", false, "pp sm"),
	)},
	{"Compras", 411, join(
		fields("id", true, "id material_code supplier_id"), fields("id", false, "plan_id"),
		fields("text", true, "status"), fields("text", false, "origin supplier_name line"),
		fields("date", true, "issued_on"), fields("date", false, "promised_on received_on"),
		fields("num", true, "quantity_ordered quantity_received"), fields("num", false, "unit_price_cop"),
		fields("int", false, "actual_lead_days"),
	)},
	{"Planes", 143, join(
		fields("id", true, "id material_code"), fields("text", true, "status"), fields("text", false, "plan_type"),
		fields("date", true, "planned_on needed_on"), fields("date", false, "executed_on cancelled_on"), fields("num", true, "quantity"),
	)},
}

//go:embed mapping.json
var defaultMapping []byte

func loadMapping(path string) (map[string]sheetMapping, error) {
	var mapping map[string]sheetMapping
	if err := json.Unmarshal(defaultMapping, &mapping); err != nil {
		return nil, err
	}
	if path == "" {
		return mapping, nil
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var overrides map[string]sheetMapping
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&overrides); err != nil {
		return nil, fmt.Errorf("mapeo: %w", err)
	}
	for key, override := range overrides {
		entry, ok := mapping[key]
		if !ok {
			return nil, fmt.Errorf("hoja lógica de mapeo desconocida: %s", key)
		}
		if override.Name != "" {
			entry.Name = override.Name
		}
		if override.HeaderRow != 0 {
			entry.HeaderRow = override.HeaderRow
		}
		if entry.HeaderRow < 1 {
			return nil, fmt.Errorf("%s: header_row debe ser positivo", key)
		}
		for column, header := range override.Columns {
			if _, ok := entry.Columns[column]; !ok || normalize(header) == "" {
				return nil, fmt.Errorf("%s: mapeo inválido para %s", key, column)
			}
			entry.Columns[column] = header
		}
		mapping[key] = entry
	}
	return mapping, nil
}

func normalize(s string) string {
	s = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n").Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "_")
}

func readWorkbook(data []byte, mapping map[string]sheetMapping, partial bool) (workbook, error) {
	var w workbook
	book, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{RawCellValue: true, UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 32 << 20})
	if err != nil {
		return w, err
	}
	defer book.Close()

	props, err := book.GetWorkbookProps()
	if err != nil {
		return w, err
	}
	date1904 := props.Date1904 != nil && *props.Date1904
	destinations := []*[]record{&w.Materials, &w.Parameters, &w.History, &w.Orders, &w.Plans}
	for i, spec := range specs {
		config := mapping[spec.key]
		name := ""
		for _, sheet := range book.GetSheetList() {
			if normalize(sheet) == normalize(config.Name) {
				if name != "" {
					return w, fmt.Errorf("nombre ambiguo de hoja %s", config.Name)
				}
				name = sheet
			}
		}
		if name == "" {
			return w, fmt.Errorf("falta hoja %s", config.Name)
		}
		data, err := book.GetRows(name)
		if err != nil {
			return w, fmt.Errorf("%s: %w", name, err)
		}
		rows, err := readSheet(data, spec, config, date1904)
		if err != nil {
			return w, err
		}
		if !partial && len(rows) != spec.count {
			return w, fmt.Errorf("%s: %d filas, se esperaban %d", name, len(rows), spec.count)
		}
		*destinations[i] = rows
	}
	return w, nil
}

func readSheet(data [][]string, spec sheetSpec, config sheetMapping, date1904 bool) ([]record, error) {
	if config.HeaderRow > len(data) {
		return nil, fmt.Errorf("%s: no se encontró la fila de encabezados %d", config.Name, config.HeaderRow)
	}
	headers := make(map[string]int)
	for i, raw := range data[config.HeaderRow-1] {
		header := normalize(raw)
		if header == "" {
			continue
		}
		if _, ok := headers[header]; ok {
			return nil, fmt.Errorf("%s: encabezado duplicado %q", config.Name, raw)
		}
		headers[header] = i
	}
	columns := make(map[string]int)
	used := make(map[int]string)
	for _, f := range spec.fields {
		idx, ok := headers[normalize(config.Columns[f.name])]
		if !ok {
			idx, ok = headers[normalize(f.name)]
		}
		if !ok {
			if f.required {
				return nil, fmt.Errorf("%s: falta columna %q", config.Name, config.Columns[f.name])
			}
			continue
		}
		if other, ok := used[idx]; ok {
			return nil, fmt.Errorf("%s: %s y %s usan el mismo encabezado", config.Name, other, f.name)
		}
		used[idx] = f.name
		columns[f.name] = idx
	}
	rows := make([]record, 0, len(data)-config.HeaderRow)
	for n, cells := range data[config.HeaderRow:] {
		populated := false
		for _, cell := range cells {
			if strings.TrimSpace(cell) != "" {
				populated = true
				break
			}
		}
		if !populated {
			continue
		}
		loc := fmt.Sprintf("%s fila %d", config.Name, config.HeaderRow+n+1)
		row := record{"source_row": loc}
		for _, f := range spec.fields {
			idx, ok := columns[f.name]
			value := ""
			if ok && idx < len(cells) {
				value = strings.TrimSpace(cells[idx])
			}
			if value == "" {
				if f.required {
					return nil, fmt.Errorf("%s: %s vacía", loc, config.Columns[f.name])
				}
				continue
			}
			parsed, err := cellValue(value, f.kind, date1904)
			if err != nil {
				return nil, fmt.Errorf("%s: %s: %w", loc, config.Columns[f.name], err)
			}
			row[f.name] = parsed
		}
		if spec.key == "Catalogo" {
			criticalities := map[string]string{}
			for key, idx := range headers {
				if (strings.HasPrefix(key, "criticidad") || strings.HasPrefix(key, "critico_")) && idx < len(cells) && strings.TrimSpace(cells[idx]) != "" {
					criticalities[key] = strings.TrimSpace(cells[idx])
				}
			}
			row["criticalities"] = criticalities
		}
		rows = append(rows, row)
	}
	return rows, nil
}

var decimalPattern = regexp.MustCompile(`^[0-9]{1,14}(\.[0-9]{1,24})?(?:[Ee][+-]?[0-9]{1,3})?$`)

func cellValue(value, kind string, date1904 bool) (any, error) {
	switch kind {
	case "id":
		if len([]rune(value)) > 80 {
			return nil, fmt.Errorf("identificador supera 80 caracteres")
		}
	case "num", "int", "rate":
		value = strings.ReplaceAll(value, ",", ".")
		if !decimalPattern.MatchString(value) {
			return nil, fmt.Errorf("se esperaba un número no negativo sin separadores de miles")
		}
		n, ok := new(big.Rat).SetString(value)
		if !ok {
			return nil, fmt.Errorf("número inválido")
		}
		if kind == "int" {
			if !n.IsInt() || n.Num().BitLen() > 31 {
				return nil, fmt.Errorf("se esperaba un entero entre 0 y 2147483647")
			}
			return int(n.Num().Int64()), nil
		}
		decimal := n.FloatString(6)
		rounded, _ := new(big.Rat).SetString(decimal)
		if (kind != "rate" && rounded.Cmp(n) != 0) || len(strings.SplitN(decimal, ".", 2)[0]) > 14 {
			return nil, fmt.Errorf("número fuera de la precisión de NUMERIC(20,6)")
		}
		return json.Number(strings.TrimRight(strings.TrimRight(decimal, "0"), ".")), nil
	case "date", "month":
		return parseDate(value, kind == "month", date1904)
	}
	return value, nil
}

func parseDate(value string, month, date1904 bool) (string, error) {
	layouts := []string{"2006-01-02", "2/1/2006", "02/01/2006"}
	if month {
		layouts = append(layouts, "2006-01")
	}
	var parsed time.Time
	for _, layout := range layouts {
		date, err := time.Parse(layout, value)
		if err == nil {
			parsed = date
			break
		}
	}
	if parsed.IsZero() {
		serial, err := strconv.ParseFloat(value, 64)
		if err != nil || serial < 1 || serial > 2958465 || serial != float64(int64(serial)) {
			return "", fmt.Errorf("fecha inválida: usa fecha Excel, ISO o día/mes/año")
		}
		parsed, err = excelize.ExcelDateToTime(serial, date1904)
		if err != nil {
			return "", err
		}
	}
	if month && parsed.Day() != 1 {
		return "", fmt.Errorf("el mes debe indicar su primer día")
	}
	return parsed.Format(time.DateOnly), nil
}

func (r record) text(key string) string { value, _ := r[key].(string); return value }
func (r record) integer(key string) int { value, _ := r[key].(int); return value }
func (r record) num(key string) *big.Rat {
	switch n := r[key].(type) {
	case json.Number:
		out, _ := new(big.Rat).SetString(string(n))
		return out
	case int:
		return big.NewRat(int64(n), 1)
	default:
		return new(big.Rat)
	}
}
func (r record) err(message string, args ...any) error {
	return fmt.Errorf("%s: %s", r.text("source_row"), fmt.Sprintf(message, args...))
}
