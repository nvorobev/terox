// Package render merges shard results and formats terminal output.
package render

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/jedib0t/go-pretty/v6/text"

	"terox/internal/db"
	"terox/internal/ui"
)

// Unwrap driver.Valuer types such as pgtype.Numeric
// instead of displaying Go struct fields.
func formatValue(v any) string {
	if v == nil {
		return "NULL"
	}
	switch t := v.(type) {
	case json.RawMessage:
		return string(t)
	case [16]byte:
		// pgx returns UUIDs as byte arrays. Display their canonical PostgreSQL spelling.
		return formatUUID(t)
	case []byte:
		return fmt.Sprintf(`\x%x`, t)
	case time.Time:
		return t.Format("2006-01-02 15:04:05.999999-07:00")
	case string:
		return t
	case float64:
		return formatFloat(t, 64)
	case float32:
		return formatFloat(float64(t), 32)
	}
	if vr, ok := v.(driver.Valuer); ok {
		if dv, err := vr.Value(); err == nil && dv != nil {
			if s, ok := dv.(string); ok {
				return trimNumeric(s) // numeric: 28.500000 -> 28.5
			}
			if _, again := dv.(driver.Valuer); !again {
				return formatValue(dv)
			}
		}
	}
	return fmt.Sprintf("%v", v)
}

// FormatValue converts a PostgreSQL value to the same stable, human-readable
// representation used by the terminal renderer. Non-terminal frontends use it
// to avoid leaking pgx implementation structs into JSON.
func FormatValue(v any) string { return formatValue(v) }

func formatUUID(b [16]byte) string {
	const hex = "0123456789abcdef"
	var buf [36]byte
	j := 0
	for i := range 16 {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			buf[j] = '-'
			j++
		}
		buf[j] = hex[b[i]>>4]
		buf[j+1] = hex[b[i]&0x0f]
		j += 2
	}
	return string(buf[:])
}

func formatFloat(f float64, bits int) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return strconv.FormatFloat(f, 'g', -1, bits)
	}
	if a := math.Abs(f); a != 0 && (a >= 1e15 || a < 1e-4) {
		return strconv.FormatFloat(f, 'g', -1, bits)
	}
	return strconv.FormatFloat(f, 'f', -1, bits)
}

func trimNumeric(s string) string {
	if !strings.Contains(s, ".") || strings.ContainsAny(s, "eE") {
		return s
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && c != '.' && c != '-' && c != '+' {
			return s
		}
	}
	t := strings.TrimRight(s, "0")
	t = strings.TrimRight(t, ".")
	if t == "" || t == "-" || t == "+" {
		return "0"
	}
	return t
}

// TableSink is implemented by non-terminal frontends that want every table as
// data, not only as box-drawing text. The rendered text still goes to
// TableText(), so the plain transcript stays identical to the terminal one.
type TableSink interface {
	io.Writer
	AddTable(header []string, rows [][]string)
	TableText() io.Writer
}

type captureWriter struct {
	table.Writer
	sink   TableSink
	header []string
	rows   [][]string
}

func tableCells(row table.Row) []string {
	out := make([]string, len(row))
	for i, cell := range row {
		out[i] = fmt.Sprint(cell)
	}
	return out
}

func (c *captureWriter) AppendHeader(row table.Row, configs ...table.RowConfig) {
	c.header = tableCells(row)
	c.Writer.AppendHeader(row, configs...)
}

func (c *captureWriter) AppendRow(row table.Row, configs ...table.RowConfig) {
	c.rows = append(c.rows, tableCells(row))
	c.Writer.AppendRow(row, configs...)
}

func (c *captureWriter) Render() string {
	c.sink.AddTable(c.header, c.rows)
	return c.Writer.Render()
}

func newWriter(out io.Writer) table.Writer {
	if sink, ok := Track(out).Destination().(TableSink); ok {
		return &captureWriter{Writer: newPlainWriter(sink.TableText()), sink: sink}
	}
	return newPlainWriter(out)
}

func newPlainWriter(out io.Writer) table.Writer {
	tw := table.NewWriter()
	tw.SetOutputMirror(out)
	tw.SetStyle(table.StyleLight)
	tw.Style().Options.SeparateRows = false
	// Preserve column case, including quoted names.
	tw.Style().Format.Header = text.FormatDefault
	tw.Style().Format.Footer = text.FormatDefault
	if ui.Enabled {
		tw.Style().Color.Header = text.Colors{text.FgGreen}
		tw.Style().Color.Border = text.Colors{text.FgHiBlack}
		tw.Style().Color.Separator = text.Colors{text.FgHiBlack}
	}
	return tw
}

func shardColumnConfig(name string) []table.ColumnConfig {
	if !ui.Enabled {
		return nil
	}
	return []table.ColumnConfig{{Name: name, Colors: text.Colors{text.FgGreen}}}
}

// Keep escape sequences out of redirected output.
func paint(c text.Color, s string) string {
	if ui.Enabled {
		return c.Sprint(s)
	}
	return s
}

func durStr(timing bool, d time.Duration) string {
	if !timing {
		return ""
	}
	return ", " + fmtDur(d)
}

// Single prints a single shard result. A nonpositive maxRows disables the display limit.
func Single(out io.Writer, res *db.Result, maxRows int, timing bool) {
	printer := Track(out)
	if res == nil {
		return
	}
	if !res.IsSelect {
		printer.Printf("OK (%d rows affected%s)\n", res.RowsAffected, durStr(timing, res.Duration))
		return
	}

	tw := newWriter(out)
	header := make(table.Row, len(res.Columns))
	for i, c := range res.Columns {
		header[i] = c
	}
	tw.AppendHeader(header)

	shown := 0
	for _, row := range res.Rows {
		if maxRows > 0 && shown >= maxRows {
			break
		}
		r := make(table.Row, len(res.Columns))
		for i := range r {
			if i < len(row) {
				r[i] = formatValue(row[i])
			} else {
				r[i] = formatValue(nil)
			}
		}
		tw.AppendRow(r)
		shown++
	}
	tw.Render()

	total := len(res.Rows)
	switch {
	case res.Truncated:
		// The fetch limit may have dropped rows before the display limit took effect.
		printer.Printf("(showing first %d; more rows exist — capped at \\maxrows; \\export writes the full result%s)\n", shown, durStr(timing, res.Duration))
	case maxRows > 0 && total > maxRows:
		printer.Printf("(%d rows, showing %d; raise with \\maxrows%s)\n", total, maxRows, durStr(timing, res.Duration))
	default:
		printer.Printf("(%d rows%s)\n", total, durStr(timing, res.Duration))
	}
}

// Multi shows merged rows with their source shard and reports shard failures separately.
func Multi(out io.Writer, results []db.ShardResult, maxRows int) {
	printer := Track(out)
	var okResults []db.ShardResult
	var errResults []db.ShardResult
	var selectResults []db.ShardResult
	var inputs [][]string
	totalRows := 0

	for _, sr := range results {
		if sr.Err != nil {
			errResults = append(errResults, sr)
			continue
		}
		if sr.Result == nil {
			continue
		}
		okResults = append(okResults, sr)
		if sr.Result.IsSelect {
			selectResults = append(selectResults, sr)
			inputs = append(inputs, sr.Result.Columns)
			totalRows += len(sr.Result.Rows)
		}
	}

	// Match repeated column names by occurrence so
	// duplicate SELECT expressions survive the merge.
	unionCols, slots := unionMultiset(inputs)
	selectShards := len(selectResults)
	anySelect := selectShards > 0

	if anySelect {
		prov := provenanceColName(unionCols)
		tw := newWriter(out)
		tw.SetColumnConfigs(shardColumnConfig(prov))
		header := make(table.Row, 0, len(unionCols)+1)
		header = append(header, prov)
		for _, c := range unionCols {
			header = append(header, c)
		}
		tw.AppendHeader(header)

		shown := 0
		truncated := false
		for k, sr := range selectResults {
			colSlot := slots[k]
			for _, row := range sr.Result.Rows {
				if maxRows > 0 && shown >= maxRows {
					truncated = true
					break
				}
				r := make(table.Row, len(unionCols)+1)
				r[0] = sr.Shard.LabelDB()
				for i := 1; i < len(r); i++ {
					r[i] = "NULL"
				}
				for i := range sr.Result.Columns {
					if i < len(colSlot) && colSlot[i] >= 0 && i < len(row) {
						r[colSlot[i]+1] = formatValue(row[i])
					}
				}
				tw.AppendRow(r)
				shown++
			}
			if truncated {
				break
			}
		}
		tw.Render()

		// A truncated shard makes the overall count a lower bound.
		dbTruncated := false
		for _, sr := range okResults {
			if sr.Result != nil && sr.Result.Truncated {
				dbTruncated = true
				break
			}
		}
		switch {
		case dbTruncated:
			printer.Printf("(showing %d row(s) across %d shards — result truncated; \\export writes the full set, or raise \\maxrows)\n", shown, selectShards)
		case truncated:
			printer.Printf("(%d rows across %d shards, showing %d; raise with \\maxrows)\n",
				totalRows, selectShards, maxRows)
		default:
			printer.Printf("(%d rows across %d shards)\n", totalRows, selectShards)
		}
	} else if len(okResults) > 0 {
		var affected int64
		for _, sr := range okResults {
			if sr.Result != nil {
				affected += sr.Result.RowsAffected
			}
		}
		printer.Printf("OK on %d shards (%d rows affected total)\n", len(okResults), affected)
	}

	// Matching names do not guarantee compatible types.
	for _, w := range DetectTypeDrift(results) {
		printer.Printf("%s %s\n", paint(text.FgYellow, "⚠"), w)
	}

	if len(errResults) > 0 {
		sort.SliceStable(errResults, func(i, j int) bool {
			return errResults[i].Shard.Position < errResults[j].Shard.Position
		})
		printer.Printf("\n%d shard(s) failed:\n", len(errResults))
		for _, sr := range errResults {
			printer.Printf("  %s %s: %v\n",
				paint(text.FgRed, "✗"), sr.Shard.LabelDB(), errDetail(sr.Err))
		}
	}
}

// Merge combines row sets by column name and occurrence, prepending a shard label and filling
// missing values with NULL.
func Merge(results []db.ShardResult) ([]string, [][]any) {
	var selectResults []db.ShardResult
	var inputs [][]string
	for _, sr := range results {
		if sr.Err != nil || sr.Result == nil || !sr.Result.IsSelect {
			continue
		}
		selectResults = append(selectResults, sr)
		inputs = append(inputs, sr.Result.Columns)
	}
	unionCols, slots := unionMultiset(inputs)
	cols := append([]string{provenanceColName(unionCols)}, unionCols...)

	var rows [][]any
	for k, sr := range selectResults {
		colSlot := slots[k]
		for _, row := range sr.Result.Rows {
			out := make([]any, len(cols))
			out[0] = sr.Shard.LabelDB()
			for i := range sr.Result.Columns {
				if i < len(colSlot) && colSlot[i] >= 0 && i < len(row) {
					out[colSlot[i]+1] = row[i]
				}
			}
			rows = append(rows, out)
		}
	}
	return cols, rows
}

// Use the maximum multiplicity across shards, not the sum, for each column name.
func unionMultiset(inputs [][]string) (unionCols []string, slots [][]int) {
	maxCount := map[string]int{}
	var nameOrder []string
	for _, cols := range inputs {
		cnt := map[string]int{}
		for _, c := range cols {
			if _, seen := maxCount[c]; !seen && cnt[c] == 0 {
				nameOrder = append(nameOrder, c)
			}
			cnt[c]++
		}
		for c, k := range cnt {
			if k > maxCount[c] {
				maxCount[c] = k
			}
		}
	}
	unionSlots := map[string][]int{}
	for _, c := range nameOrder {
		for k := 0; k < maxCount[c]; k++ {
			unionSlots[c] = append(unionSlots[c], len(unionCols))
			unionCols = append(unionCols, c)
		}
	}
	slots = make([][]int, len(inputs))
	for ii, cols := range inputs {
		s := make([]int, len(cols))
		occ := map[string]int{}
		for i, c := range cols {
			k := occ[c]
			occ[c]++
			if sl := unionSlots[c]; k < len(sl) {
				s[i] = sl[k]
			} else {
				s[i] = -1
			}
		}
		slots[ii] = s
	}
	return unionCols, slots
}

// Type modifiers distinguish columns with the same OID but different lengths or precision.
type colSig struct {
	oid uint32
	mod int32
}

// SortMerged stably sorts rows in place across shards. Numeric strings compare as numbers and
// NULLs sort last in either direction.
func SortMerged(cols []string, rows [][]any, col string, desc bool) error {
	idx := -1
	for i, c := range cols {
		if c == col {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("--order-by: column %q not found (available: %s)", col, strings.Join(cols, ", "))
	}
	// Parsing an exact decimal once per row avoids repeating it O(n log n) times.
	type keyed struct {
		row      []any
		instant  time.Time
		temporal bool
		kind     int
		num      *big.Rat
		text     string
	}
	keys := make([]keyed, len(rows))
	for i, row := range rows {
		var v any
		if idx < len(row) {
			v = row[idx]
		}
		k, n, s := sortKey(v)
		if interval, ok := v.(pgtype.Interval); ok && interval.Valid {
			// PostgreSQL compares months as 30 days. The full range exceeds int64.
			days := int64(interval.Months)*30 + int64(interval.Days)
			us := new(big.Int).Mul(big.NewInt(days), big.NewInt(86400000000))
			us.Add(us, big.NewInt(interval.Microseconds))
			k, n = 0, new(big.Rat).SetInt(us)
		}
		t, isTime := v.(time.Time)
		keys[i] = keyed{row, t, isTime, k, n, s}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if keys[i].temporal && keys[j].temporal {
			if desc {
				return keys[i].instant.After(keys[j].instant)
			}
			return keys[i].instant.Before(keys[j].instant)
		}
		ki, fi, si := keys[i].kind, keys[i].num, keys[i].text
		kj, fj, sj := keys[j].kind, keys[j].num, keys[j].text
		if ki != kj {
			// Reverse only numeric subgroups, keeping text and NULL last.
			if ki <= 2 && kj <= 2 && desc {
				return ki > kj
			}
			return ki < kj
		}
		switch ki {
		case 0:
			cmp := fi.Cmp(fj)
			if desc {
				return cmp > 0
			}
			return cmp < 0
		case 3:
			if si == sj {
				return false
			}
			if desc {
				return si > sj
			}
			return si < sj
		default:
			return false // Identical special values (including NULL) sort stably.
		}
	})
	for i, k := range keys {
		rows[i] = k.row
	}
	return nil
}

// Numeric order: -Infinity, finite, Infinity, NaN, then text and NULL.
var decimalKey = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]{1,5})?$`)

func sortKey(v any) (int, *big.Rat, string) {
	if v == nil {
		return 4, nil, ""
	}
	text := formatValue(v)
	s := strings.TrimSpace(text)
	switch v.(type) {
	case float32, float64, driver.Valuer:
		switch s {
		case "-Inf", "-Infinity":
			return -1, nil, ""
		case "+Inf", "Infinity", "+Infinity":
			return 1, nil, ""
		case "NaN":
			return 2, nil, ""
		}
	}
	if decimalKey.MatchString(s) {
		if n, ok := new(big.Rat).SetString(s); ok {
			return 0, n, ""
		}
	}
	return 3, nil, text
}

// Only finite base-ten inputs enter the rational accumulator. Its denominator
// has no prime factors other than 2 and 5, so a finite exact decimal exists.
func exactTotal(n *big.Rat) any {
	if n.IsInt() && n.Num().IsInt64() {
		return n.Num().Int64()
	}
	places, _ := n.FloatPrec()
	return json.Number(n.FloatString(places))
}

// Aggregate sums numeric columns across shards and retains only common nonnumeric values. The
// synthetic shard column is omitted.
func Aggregate(cols []string, rows [][]any) ([]string, [][]any) {
	return AggregateTyped(cols, rows, nil)
}

// AggregateSchema describes the client-side sum, not its individual inputs.
// Exact sums are unbounded decimal values, even for integer inputs.
func AggregateSchema(schema []db.Column) []db.Column {
	out := append([]db.Column(nil), schema...)
	for i, c := range out {
		switch c.DataTypeOID {
		case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.Float4OID, pgtype.Float8OID, pgtype.NumericOID:
			out[i].DataTypeOID = pgtype.NumericOID
			out[i].TypeModifier = -1
			out[i].TypeName = db.TypeName(pgtype.NumericOID, -1)
		}
	}
	return out
}

// AggregateTyped uses PostgreSQL column types when available: textual IDs
// such as '001' are labels, not counts. Untyped input retains numeric inference.
func AggregateTyped(cols []string, rows [][]any, schema []db.Column) ([]string, [][]any) {
	if len(cols) <= 1 {
		return cols, rows
	}
	outCols := append([]string(nil), cols[1:]...)
	if len(rows) == 0 {
		return outCols, nil // Empty input is not a single row of NULLs.
	}
	n := len(outCols)
	sums := make([]big.Rat, n)
	special := make([]float64, n)
	allNum := make([]bool, n)
	anyVal := make([]bool, n)
	common := make([]any, n)
	haveCommon := make([]bool, n)
	mixed := make([]bool, n)
	for i := range allNum {
		allNum[i] = true
		if i+1 < len(schema) {
			switch schema[i+1].DataTypeOID {
			case 0, pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.Float4OID, pgtype.Float8OID, pgtype.NumericOID:
			default:
				allNum[i] = false
			}
		}
	}
	for _, row := range rows {
		for i := 0; i < n; i++ {
			ci := i + 1
			if ci >= len(row) || row[ci] == nil {
				// SUM ignores NULL, but it is not equal to a non-NULL label.
				mixed[i] = true
				continue
			}
			v := row[ci]
			anyVal[i] = true
			if allNum[i] {
				kind, num, _ := sortKey(v)
				switch kind {
				case 0:
					sums[i].Add(&sums[i], num)
				case -1, 1:
					special[i] += math.Inf(kind)
				case 2:
					special[i] = math.NaN()
				default:
					allNum[i] = false
				}
			}
			// time.Time includes the session's Location; compare instants instead.
			if instant, ok := v.(time.Time); ok {
				v = instant.UTC()
			}
			if !haveCommon[i] {
				common[i], haveCommon[i] = v, true
			} else if !mixed[i] && !reflect.DeepEqual(common[i], v) {
				mixed[i] = true
			}
		}
	}
	out := make([]any, n)
	for i := 0; i < n; i++ {
		switch {
		case !anyVal[i]:
			out[i] = nil
		case allNum[i] && special[i] != 0:
			out[i] = special[i]
		case allNum[i]:
			out[i] = exactTotal(&sums[i])
		case !mixed[i]:
			out[i] = common[i]
		case i+1 < len(schema) && schema[i+1].DataTypeOID != 0 && schema[i+1].DataTypeOID != pgtype.TextOID && schema[i+1].DataTypeOID != pgtype.VarcharOID:
			// An empty string is not a valid value for e.g. bool or an array.
			out[i] = nil
		default:
			out[i] = ""
		}
	}
	return outCols, [][]any{out}
}

// MissingColumns reports absent inputs to an aggregate, not SQL NULLs.
// Use the merge slots so duplicate names and reordered columns stay distinct.
func MissingColumns(results []db.ShardResult) []string {
	var inputs [][]string
	for _, sr := range results {
		if sr.Err == nil && sr.Result != nil && sr.Result.IsSelect {
			inputs = append(inputs, sr.Result.Columns)
		}
	}
	if len(inputs) < 2 {
		return nil
	}
	cols, slots := unionMultiset(inputs)
	counts := make([]int, len(cols))
	for _, indices := range slots {
		for _, i := range indices {
			counts[i]++
		}
	}
	var warnings []string
	for i, n := range counts {
		if n < len(inputs) {
			warnings = append(warnings, fmt.Sprintf("column %q present on %d/%d responding shards (output column %d)", cols[i], n, len(inputs), i+1))
		}
	}
	return warnings
}

// DetectTypeDrift reports conflicting types for corresponding columns on different shards.
func DetectTypeDrift(results []db.ShardResult) []string {
	sigsByCol := map[string]map[colSig]bool{}
	var order []string
	for _, sr := range results {
		if sr.Err != nil || sr.Result == nil || !sr.Result.IsSelect {
			continue
		}
		occ := map[string]int{}
		for i, name := range sr.Result.Columns {
			k := occ[name]
			occ[name]++
			if i >= len(sr.Result.ColTypes) {
				continue
			}
			oid := sr.Result.ColTypes[i]
			if oid == 0 {
				continue // An unknown OID is not evidence of a mismatch.
			}
			mod := int32(-1)
			if i < len(sr.Result.ColMods) {
				mod = sr.Result.ColMods[i]
			}
			key := fmt.Sprintf("%s#%d", name, k)
			m := sigsByCol[key]
			if m == nil {
				m = map[colSig]bool{}
				sigsByCol[key] = m
				order = append(order, key)
			}
			m[colSig{oid, mod}] = true
		}
	}
	var warns []string
	for _, key := range order {
		sigs := sigsByCol[key]
		if len(sigs) <= 1 {
			continue
		}
		name := key[:strings.LastIndexByte(key, '#')]
		warns = append(warns, fmt.Sprintf("column %q has differing types across shards (%s)", name, formatSigs(sigs)))
	}
	return warns
}

func formatSigs(set map[colSig]bool) string {
	list := make([]colSig, 0, len(set))
	for s := range set {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].oid != list[j].oid {
			return list[i].oid < list[j].oid
		}
		return list[i].mod < list[j].mod
	})
	parts := make([]string, len(list))
	for i, s := range list {
		parts[i] = db.TypeName(s.oid, s.mod)
	}
	return strings.Join(parts, ", ")
}

// MergedSchema takes each column's type from the first shard supplying that occurrence. The
// synthetic shard column is text.
func MergedSchema(results []db.ShardResult, mergedCols []string) []db.Column {
	seen := map[string]colSig{}
	for _, sr := range results {
		if sr.Err != nil || sr.Result == nil {
			continue
		}
		occ := map[string]int{}
		for i, name := range sr.Result.Columns {
			k := occ[name]
			occ[name]++
			key := fmt.Sprintf("%s#%d", name, k)
			if _, ok := seen[key]; ok {
				continue
			}
			var oid uint32
			if i < len(sr.Result.ColTypes) {
				oid = sr.Result.ColTypes[i]
			}
			mod := int32(-1)
			if i < len(sr.Result.ColMods) {
				mod = sr.Result.ColMods[i]
			}
			seen[key] = colSig{oid, mod}
		}
	}
	out := make([]db.Column, len(mergedCols))
	occ := map[string]int{}
	for i, name := range mergedCols {
		k := occ[name]
		occ[name]++
		key := fmt.Sprintf("%s#%d", name, k)
		if sig, ok := seen[key]; ok {
			out[i] = db.Column{Name: name, DataTypeOID: sig.oid, TypeModifier: sig.mod, TypeName: db.TypeName(sig.oid, sig.mod), Occurrence: k}
		} else {
			out[i] = db.Column{Name: name, TypeName: "text", Occurrence: k, Synthetic: true}
		}
	}
	return out
}

// SchemaCheckStatus distinguishes complete, partial and skipped type checks. No warning alone
// does not prove that types match.
func SchemaCheckStatus(schema []db.Column) string {
	real, typed, unknown := 0, 0, 0
	for _, c := range schema {
		if c.Synthetic {
			continue
		}
		real++
		if c.DataTypeOID == 0 {
			unknown++
		} else {
			typed++
		}
	}
	switch {
	case real == 0 || typed == 0:
		return "skipped"
	case unknown > 0:
		return "partial"
	default:
		return "complete"
	}
}

// The synthetic column must not hide a user column named shard or _terox_shard.
func provenanceColName(unionCols []string) string {
	taken := make(map[string]bool, len(unionCols))
	for _, c := range unionCols {
		taken[c] = true
	}
	if !taken["shard"] {
		return "shard"
	}
	name := "_terox_shard"
	for taken[name] {
		name += "_"
	}
	return name
}

// Table prints a table with a caller-supplied header and summary.
func Table(out io.Writer, headers []string, rows [][]string, footer string) {
	printer := Track(out)
	tw := newWriter(out)
	if len(headers) > 0 && headers[0] == "shard" {
		tw.SetColumnConfigs(shardColumnConfig("shard"))
	}
	hr := make(table.Row, len(headers))
	for i, h := range headers {
		hr[i] = h
	}
	tw.AppendHeader(hr)
	for _, row := range rows {
		rr := make(table.Row, len(row))
		for i, c := range row {
			rr[i] = c
		}
		tw.AppendRow(rr)
	}
	tw.Render()
	if footer != "" {
		printer.Println(footer)
	}
}

// AnyTable formats merged rows containing native database values.
func AnyTable(out io.Writer, cols []string, rows [][]any, footer string) {
	printer := Track(out)
	tw := newWriter(out)
	if len(cols) > 0 && (cols[0] == "shard" || cols[0] == "_terox_shard") {
		tw.SetColumnConfigs(shardColumnConfig(cols[0]))
	}
	hr := make(table.Row, len(cols))
	for i, c := range cols {
		hr[i] = c
	}
	tw.AppendHeader(hr)
	for _, row := range rows {
		rr := make(table.Row, len(cols))
		for i := range cols {
			if i < len(row) {
				rr[i] = formatValue(row[i])
			} else {
				rr[i] = formatValue(nil)
			}
		}
		tw.AppendRow(rr)
	}
	tw.Render()
	if footer != "" {
		printer.Println(footer)
	}
}

// Vertical displays a shard result one field per line.
func Vertical(out io.Writer, res *db.Result, maxRows int, timing bool) {
	printer := Track(out)
	if res == nil {
		return
	}
	if !res.IsSelect {
		printer.Printf("OK (%d rows affected%s)\n", res.RowsAffected, durStr(timing, res.Duration))
		return
	}
	width := 0
	for _, c := range res.Columns {
		if len(c) > width {
			width = len(c)
		}
	}
	shown := 0
	for i, row := range res.Rows {
		if maxRows > 0 && shown >= maxRows {
			break
		}
		printer.Printf("%s[ row %d ]%s\n", paint(text.FgHiBlack, "-"), i+1, paint(text.FgHiBlack, strings.Repeat("-", 20)))
		for j, c := range res.Columns {
			var v any
			if j < len(row) {
				v = row[j]
			}
			printer.Printf("%-*s | %s\n", width, paint(text.FgGreen, c), formatValue(v))
		}
		shown++
	}
	switch {
	case res.Truncated:
		// The display limit can stop iteration before the end of the fetched rows.
		printer.Printf("(showing first %d; more rows exist — capped at \\maxrows; \\export writes the full result%s)\n", shown, durStr(timing, res.Duration))
	case maxRows > 0 && len(res.Rows) > maxRows:
		printer.Printf("(%d rows, showing %d; raise with \\maxrows%s)\n", len(res.Rows), maxRows, durStr(timing, res.Duration))
	default:
		printer.Printf("(%d rows%s)\n", len(res.Rows), durStr(timing, res.Duration))
	}
}

// WriteSingle reports a write or migration on one shard.
func WriteSingle(out io.Writer, res db.ExecResult) {
	printer := Track(out)
	if res.Err != nil {
		printer.Printf("%s %s: %v (%s)\n",
			paint(text.FgRed, "FAIL"), res.Shard.LabelDB(), errDetail(res.Err), fmtDur(res.Duration))
		return
	}
	printer.Printf("%s %s — %d rows affected (%s)\n",
		paint(text.FgGreen, "OK"), res.Shard.LabelDB(), res.Affected, fmtDur(res.Duration))
}

// ExecResults reports write outcomes for each shard.
func ExecResults(out io.Writer, results []db.ExecResult) {
	printer := Track(out)
	tw := newWriter(out)
	tw.SetColumnConfigs(shardColumnConfig("shard"))
	tw.AppendHeader(table.Row{"shard", "status", "rows", "time"})

	ok, failed, pending := 0, 0, 0
	var errs []db.ExecResult
	for _, r := range results {
		status := paint(text.FgGreen, "OK")
		rows := fmt.Sprintf("%d", r.Affected)
		if r.NotStarted {
			status = paint(text.FgYellow, "PENDING")
			rows = "-"
			pending++
		} else if r.Err != nil {
			status = paint(text.FgRed, "FAIL")
			rows = "-"
			failed++
			errs = append(errs, r)
		} else {
			ok++
		}
		tw.AppendRow(table.Row{r.Shard.LabelDB(), status, rows, fmtDur(r.Duration)})
	}
	tw.Render()
	if pending > 0 {
		printer.Printf("summary: %d OK, %d failed, %d pending (of %d)\n", ok, failed, pending, len(results))
	} else {
		printer.Printf("summary: %d OK, %d failed (of %d)\n", ok, failed, len(results))
	}

	for _, e := range errs {
		printer.Printf("  %s %s: %v\n",
			paint(text.FgRed, "✗"), e.Shard.LabelDB(), errDetail(e.Err))
	}
}

func oneLine(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
}

func errDetail(err error) string {
	info := db.ClassifyError(err)
	if info == nil {
		return ""
	}
	if info.SQLState != "" {
		return "[" + info.SQLState + "] " + oneLine(info.Message)
	}
	return oneLine(info.Message)
}

func fmtDur(d time.Duration) string {
	if d >= time.Second {
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}
