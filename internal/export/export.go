// Package export serializes query results as CSV or JSON.
package export

import (
	"bufio"
	"bytes"
	"database/sql/driver"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Preserve text as UTF-8. Encode binary values containing NUL or invalid UTF-8 as hex to avoid
// lossy JSON replacement characters.
func bytesValue(b []byte) string {
	if utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 {
		return string(b)
	}
	return `\x` + hex.EncodeToString(b)
}

func formatUUID(b [16]byte) string {
	const hexdig = "0123456789abcdef"
	var buf [36]byte
	j := 0
	for i := range 16 {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			buf[j] = '-'
			j++
		}
		buf[j] = hexdig[b[i]>>4]
		buf[j+1] = hexdig[b[i]&0x0f]
		j += 2
	}
	return string(buf[:])
}

func cell(v any) string {
	text, _ := csvValue(v)
	return text
}

// CSV distinguishes an unquoted NULL from the quoted empty string.
func csvValue(v any) (string, bool) {
	if v == nil {
		return "", true
	}
	if vr, ok := v.(driver.Valuer); ok {
		if dv, err := vr.Value(); err == nil {
			if dv == nil {
				return "", true
			}
			if s, ok := dv.(string); ok {
				return trimNumeric(s), false
			}
			if _, again := dv.(driver.Valuer); again {
				return fmt.Sprint(dv), false
			}
			v = dv
		}
	}
	return csvText(v), false
}

func csvText(v any) string {
	switch t := v.(type) {
	case json.RawMessage:
		return string(t)
	case [16]byte:
		return formatUUID(t)
	case []byte:
		return bytesValue(t)
	case time.Time:
		return t.Format(time.RFC3339Nano)
	case string:
		return t
	case float64:
		return formatFloat(t, 64)
	case float32:
		return formatFloat(float64(t), 32)
	}
	return fmt.Sprint(v)
}

func jsonValue(v any) any {
	switch t := v.(type) {
	case time.Time:
		return t.Format(time.RFC3339Nano)
	case [16]byte:
		return formatUUID(t)
	case []byte:
		return bytesValue(t)
	case float64:
		return jsonFloat(t, 64)
	case float32:
		return jsonFloat(float64(t), 32)
	}
	if vr, ok := v.(driver.Valuer); ok {
		if dv, err := vr.Value(); err == nil {
			if dv == nil {
				return nil
			}
			if s, ok := dv.(string); ok {
				// json.Number must contain a valid JSON number,
				// not just a PostgreSQL numeric literal.
				if n := trimNumeric(s); isDecimalStr(s) && json.Valid([]byte(n)) {
					return json.Number(n)
				}
				return s
			}
			if _, again := dv.(driver.Valuer); !again {
				return jsonValue(dv)
			}
			return fmt.Sprintf("%v", dv)
		}
	}
	return v
}

// JSON cannot represent nonfinite numbers as numeric literals.
func jsonFloat(f float64, bits int) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return json.Number(formatFloat(f, bits))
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

func isDecimalStr(s string) bool {
	if s == "" || strings.ContainsAny(s, "eE") {
		return false
	}
	dot := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c == '.':
			if dot {
				return false
			}
			dot = true
		case (c == '-' || c == '+') && i == 0:
		default:
			return false
		}
	}
	return dot || strings.ContainsAny(s, "0123456789")
}

func trimNumeric(s string) string {
	if !strings.Contains(s, ".") || strings.ContainsAny(s, "eE") {
		return s
	}
	if !isDecimalStr(s) {
		return s
	}
	t := strings.TrimRight(s, "0")
	t = strings.TrimRight(t, ".")
	if t == "" || t == "-" || t == "+" {
		return "0"
	}
	return t
}

var numberRe = regexp.MustCompile(`^[-+]?[0-9]*\.?[0-9]+([eE][-+]?[0-9]+)?$`)

// Neutralize spreadsheet formulas without turning genuine signed numbers into text.
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	// Leading tabs and carriage returns can trigger formula evaluation on their own.
	if s[0] == '\t' || s[0] == '\r' {
		return "'" + s
	}
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i == len(s) {
		return s
	}
	switch s[i] {
	case '=', '+', '-', '@':
		if numberRe.MatchString(s) || numberRe.MatchString(s[i:]) {
			return s
		}
		return "'" + s
	}
	return s
}

func checkRowWidth(ncols, nrow int) error {
	if nrow != ncols {
		return fmt.Errorf("export: row has %d values but there are %d columns", nrow, ncols)
	}
	return nil
}

func safeHeaders(cols []string) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = csvSafe(c)
	}
	return out
}

// WriteCSV writes a header followed by the data rows.
func WriteCSV(w io.Writer, cols []string, rows [][]any) error {
	stream, err := NewCSVStream(w, cols)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := stream.WriteRow(row); err != nil {
			return err
		}
	}
	return stream.Close()
}

// Duplicate names would overwrite JSON keys. Skip suffixes already used by real columns.
func disambiguateColumns(cols []string) []string {
	used := make(map[string]bool, len(cols))
	keys := make([]string, len(cols))
	for i, c := range cols {
		k := c
		for n := 2; used[k]; n++ {
			k = fmt.Sprintf("%s_%d", c, n)
		}
		used[k] = true
		keys[i] = k
	}
	return keys
}

// RowStreamer writes results incrementally without buffering the full result set.
type RowStreamer interface {
	WriteRow(row []any) error
	Rows() int
	Close() error
}

type csvStream struct {
	w     *bufio.Writer
	width int
	n     int
}

func NewCSVStream(w io.Writer, cols []string) (RowStreamer, error) {
	buf := bufio.NewWriter(w)
	header := csv.NewWriter(buf)
	if err := header.Write(safeHeaders(cols)); err != nil {
		return nil, err
	}
	header.Flush()
	if err := header.Error(); err != nil {
		return nil, err
	}
	return &csvStream{w: buf, width: len(cols)}, nil
}

// WriteRow quotes empty text so PostgreSQL COPY can distinguish it from NULL.
// encoding/csv would write both as an unquoted empty field.
func (s *csvStream) WriteRow(row []any) error {
	if err := checkRowWidth(s.width, len(row)); err != nil {
		return err
	}
	for i, v := range row {
		if i > 0 {
			if err := s.w.WriteByte(','); err != nil {
				return err
			}
		}
		text, isNull := csvValue(v)
		if isNull {
			continue
		}
		text = csvSafe(text)
		first, _ := utf8.DecodeRuneInString(text)
		if text == "" || text == `\.` || strings.ContainsAny(text, ",\"\r\n") || unicode.IsSpace(first) {
			text = `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
		}
		if _, err := s.w.WriteString(text); err != nil {
			return err
		}
	}
	if err := s.w.WriteByte('\n'); err != nil {
		return err
	}
	s.n++
	return nil
}
func (s *csvStream) Rows() int { return s.n }
func (s *csvStream) Close() error {
	return s.w.Flush()
}

type jsonStream struct {
	w    io.Writer
	keys []string
	n    int
	err  error
}

// NewJSONStream opens a JSON array for incremental row output.
func NewJSONStream(w io.Writer, cols []string) (RowStreamer, error) {
	if _, err := io.WriteString(w, "[\n"); err != nil {
		return nil, err
	}
	return &jsonStream{w: w, keys: disambiguateColumns(cols)}, nil
}

func (s *jsonStream) WriteRow(row []any) error {
	if s.err != nil {
		return s.err
	}
	if err := checkRowWidth(len(s.keys), len(row)); err != nil {
		s.err = err
		return err
	}
	obj := make(map[string]any, len(s.keys))
	for i, k := range s.keys {
		obj[k] = jsonValue(row[i])
	}
	b, err := json.Marshal(obj)
	if err != nil {
		s.err = err
		return err
	}
	sep := "  "
	if s.n > 0 {
		sep = ",\n  "
	}
	if _, err := io.WriteString(s.w, sep); err != nil {
		s.err = err
		return err
	}
	if _, err := s.w.Write(b); err != nil {
		s.err = err
		return err
	}
	s.n++
	return nil
}

func (s *jsonStream) Rows() int { return s.n }

func (s *jsonStream) Close() error {
	if s.err != nil {
		return s.err
	}
	_, err := io.WriteString(s.w, "\n]\n")
	return err
}

// QuorumSummary reports how many shards agreed on the query result.
type QuorumSummary struct {
	Agree      int      `json:"agree"`
	Responding int      `json:"responding"`
	Diverged   []string `json:"diverged"`
}

// Envelope uses positional rows so duplicate column names survive JSON serialization.
// SchemaVersion identifies the contract consumed by scripts and CI.
type Envelope struct {
	Quorum        *QuorumSummary `json:"quorum,omitempty"`
	SchemaVersion int            `json:"schema_version"`
	Target        string         `json:"target,omitempty"`
	Columns       []string       `json:"columns"`
	Rows          [][]any        `json:"rows"`
	RowCount      int            `json:"row_count"`
	Shards        ShardSummary   `json:"shards"`
	// Errors is always present, even when no shard failed.
	Errors []ShardError `json:"errors"`
	// Warnings is an empty array when there are no warnings, never null.
	Warnings []string `json:"warnings"`
	// Truncated reports whether any shard reached its row cap with more rows available.
	Truncated bool `json:"truncated"`
	// Schema includes occurrence numbers to distinguish duplicate column names.
	Schema []ColumnJSON `json:"schema"`
	// SchemaCheck indicates whether type comparison covered the entire result.
	SchemaCheck string          `json:"schema_check,omitempty"`
	ShardMeta   []ShardMetaJSON `json:"shard_meta"`
}

// ShardMetaJSON identifies the server and backend that produced a shard result.
type ShardMetaJSON struct {
	Shard         string `json:"shard"`
	OK            bool   `json:"ok"`
	ServerVersion string `json:"server_version,omitempty"`
	BackendPID    uint32 `json:"backend_pid,omitempty"`
	DurationMS    int64  `json:"duration_ms"`
	SQLState      string `json:"sqlstate,omitempty"`
}

// ColumnJSON describes a result column in the JSON schema.
type ColumnJSON struct {
	Name       string `json:"name"`
	TypeOID    uint32 `json:"type_oid"`
	TypeName   string `json:"type_name"`
	Typmod     int32  `json:"typmod,omitempty"`
	Occurrence int    `json:"occurrence"`
	Synthetic  bool   `json:"synthetic,omitempty"`
}

// ShardSummary counts outcomes across the selected shards.
type ShardSummary struct {
	Total     int `json:"total"`
	OK        int `json:"ok"`
	Failed    int `json:"failed"`
	Truncated int `json:"truncated"`
}

// ShardError identifies a failed shard and includes SQLSTATE when available.
type ShardError struct {
	Shard    string `json:"shard"`
	SQLState string `json:"sqlstate,omitempty"`
	Severity string `json:"severity,omitempty"`
	Message  string `json:"message"`
	Kind     string `json:"kind,omitempty"`
}

// ShardResultJSON keeps one shard's schema and rows together.
type ShardResultJSON struct {
	Shard         string      `json:"shard"`
	Columns       []string    `json:"columns"`
	Rows          [][]any     `json:"rows"`
	Truncated     bool        `json:"truncated"`
	ServerVersion string      `json:"server_version,omitempty"`
	BackendPID    uint32      `json:"backend_pid,omitempty"`
	DurationMS    int64       `json:"duration_ms"`
	Error         *ShardError `json:"error,omitempty"`
}

// PerShardEnvelope preserves independent result sets instead of merging columns.
type PerShardEnvelope struct {
	SchemaVersion int               `json:"schema_version"`
	Target        string            `json:"target,omitempty"`
	Mode          string            `json:"mode"`
	Shards        ShardSummary      `json:"shards"`
	Results       []ShardResultJSON `json:"results"`
}

// WritePerShardEnvelope emits results with a separate schema per shard.
func WritePerShardEnvelope(out io.Writer, env PerShardEnvelope) error {
	if env.Results == nil {
		env.Results = []ShardResultJSON{}
	}
	for i := range env.Results {
		if env.Results[i].Columns == nil {
			env.Results[i].Columns = []string{}
		}
		if env.Results[i].Rows == nil {
			env.Results[i].Rows = [][]any{}
		}
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(env)
}

// RowValues converts database values to their JSON representations.
func RowValues(rows [][]any) [][]any {
	out := make([][]any, len(rows))
	for i, row := range rows {
		vals := make([]any, len(row))
		for j, v := range row {
			if v == nil {
				vals[j] = nil
			} else {
				vals[j] = jsonValue(v)
			}
		}
		out[i] = vals
	}
	return out
}

// WriteEnvelope writes the merged result as indented JSON.
func WriteEnvelope(w io.Writer, env Envelope) error {
	if env.Columns == nil {
		env.Columns = []string{}
	}
	if env.Rows == nil {
		env.Rows = [][]any{}
	}
	if env.Errors == nil {
		env.Errors = []ShardError{}
	}
	if env.Warnings == nil {
		env.Warnings = []string{}
	}
	if env.Schema == nil {
		env.Schema = []ColumnJSON{}
	}
	if env.ShardMeta == nil {
		env.ShardMeta = []ShardMetaJSON{}
	}
	env.RowCount = len(env.Rows)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(env)
}

// WriteJSON writes an array of row objects with unique column keys.
func WriteJSON(w io.Writer, cols []string, rows [][]any) error {
	keys := disambiguateColumns(cols)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if err := checkRowWidth(len(keys), len(row)); err != nil {
			return err
		}
		obj := make(map[string]any, len(keys))
		for i, k := range keys {
			obj[k] = jsonValue(row[i])
		}
		out = append(out, obj)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}
