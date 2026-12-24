package db

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// pgx normally scans SQL arrays into a flat []any. Register codecs only
// for types in this result on the connection that owns the rows.
func registerArrayCodecs(rows pgx.Rows) {
	if rows.Conn() == nil {
		return
	}
	m := rows.Conn().TypeMap()
	for _, f := range rows.FieldDescriptions() {
		typ, ok := m.TypeForOID(f.DataTypeOID)
		if !ok {
			continue
		}
		if codec, ok := typ.Codec.(*pgtype.ArrayCodec); ok {
			m.RegisterType(&pgtype.Type{Name: typ.Name, OID: typ.OID, Codec: &valueArrayCodec{codec}})
		}
	}
}

type valueArrayCodec struct{ *pgtype.ArrayCodec }

func (c *valueArrayCodec) DecodeValue(m *pgtype.Map, oid uint32, format int16, src []byte) (any, error) {
	if src == nil {
		return nil, nil
	}
	var a pgtype.Array[any]
	if err := m.Scan(oid, format, src, &a); err != nil {
		return nil, err
	}
	out := pgtype.Array[json.RawMessage]{Dims: a.Dims, Valid: a.Valid, Elements: make([]json.RawMessage, len(a.Elements))}
	for i, v := range a.Elements {
		if v == nil {
			continue
		}
		switch x := v.(type) {
		case time.Time:
			// Compare instants independently of each server's TimeZone. Keep
			// wall-clock timestamps and dates in their own calendars.
			if c.ElementType.OID == pgtype.TimestamptzOID {
				x = x.UTC()
			}
			v = x.Format(time.RFC3339Nano)
		case pgtype.Time, pgtype.Interval:
			text, err := x.(driver.Valuer).Value()
			if err != nil {
				return nil, err
			}
			v = text
		case []byte:
			v = fmt.Sprintf(`\x%x`, x)
		case [16]byte:
			v = fmt.Sprintf("%x-%x-%x-%x-%x", x[:4], x[4:6], x[6:8], x[8:10], x[10:])
		case float32:
			v = arrayFloat(float64(x), x)
		case float64:
			v = arrayFloat(x, x)
		case pgtype.InfinityModifier:
			v = x.String()
		case pgtype.Numeric:
			if x.InfinityModifier != pgtype.Finite {
				v = x.InfinityModifier.String()
			} else if x.Valid && !x.NaN {
				text, err := x.Value()
				if err != nil {
					return nil, err
				}
				decimal := text.(string)
				if strings.Contains(decimal, ".") {
					decimal = strings.TrimSuffix(strings.TrimRight(decimal, "0"), ".")
				}
				v = json.Number(decimal)
			}
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		out.Elements[i] = raw
	}
	return JSONArray{value: out}, nil
}

func arrayFloat(f float64, value any) any {
	switch {
	case f == 0:
		return 0
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return value
}

// JSONArray retains dimensions, lower bounds and SQL NULL markers for quorum.
// The JSON representation alone cannot distinguish NULL from 'null'::jsonb.
type JSONArray struct{ value pgtype.Array[json.RawMessage] }

func (a JSONArray) String() string {
	raw, _ := a.MarshalJSON()
	return string(raw)
}

// pgx's default array decoder converts JSON numbers to float64 and flattens
// dimensions. Scan the elements as raw JSON and keep the original nesting.
type jsonArrayCodec struct{ *pgtype.ArrayCodec }

func (c *jsonArrayCodec) DecodeValue(m *pgtype.Map, oid uint32, format int16, src []byte) (any, error) {
	if src == nil {
		return nil, nil
	}
	var a pgtype.Array[json.RawMessage]
	if err := m.Scan(oid, format, src, &a); err != nil {
		return nil, err
	}
	return JSONArray{value: a}, nil
}

func (array JSONArray) MarshalJSON() ([]byte, error) {
	a := array.value
	var write func([]byte, []pgtype.ArrayDimension) []byte
	write = func(buf []byte, dims []pgtype.ArrayDimension) []byte {
		buf = append(buf, '[')
		if len(dims) > 0 {
			for i := int32(0); i < dims[0].Length; i++ {
				if i != 0 {
					buf = append(buf, ',')
				}
				if len(dims) > 1 {
					buf = write(buf, dims[1:])
					continue
				}
				value := a.Elements[0]
				a.Elements = a.Elements[1:]
				if value == nil {
					buf = append(buf, "null"...)
				} else {
					buf = append(buf, value...)
				}
			}
		}
		return append(buf, ']')
	}
	return write(nil, a.Dims), nil
}

// ComparisonInfo preserves what cannot be represented in a plain JSON array.
// NULL positions are one-based in PostgreSQL storage order.
func (a JSONArray) ComparisonInfo() string {
	var b strings.Builder
	for _, d := range a.value.Dims {
		fmt.Fprintf(&b, "[%d:%d]", d.LowerBound, int64(d.LowerBound)+int64(d.Length)-1)
	}
	sep := " SQL NULL: "
	for i, elem := range a.value.Elements {
		if elem == nil {
			fmt.Fprintf(&b, "%s%d", sep, i+1)
			sep = ","
		}
	}
	return b.String()
}
