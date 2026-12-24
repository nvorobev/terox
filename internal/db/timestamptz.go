package db

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func registerTimeCodecs(m *pgtype.Map) {
	for _, spec := range []struct {
		name, span                       string
		oid, array, rangeOID, rangeArray uint32
		codec                            pgtype.Codec
	}{
		{"timestamp", "tsrange", pgtype.TimestampOID, pgtype.TimestampArrayOID, pgtype.TsrangeOID, pgtype.TsrangeArrayOID, &pgtype.TimestampCodec{}},
		{"timestamptz", "tstzrange", pgtype.TimestamptzOID, pgtype.TimestamptzArrayOID, pgtype.TstzrangeOID, pgtype.TstzrangeArrayOID, &pgtype.TimestamptzCodec{}},
	} {
		ts := &pgtype.Type{Name: spec.name, OID: spec.oid, Codec: &timestampCodec{spec.codec}}
		span := &pgtype.Type{Name: spec.span, OID: spec.rangeOID, Codec: &instantRangeCodec{&pgtype.RangeCodec{ElementType: ts}}}
		m.RegisterType(ts)
		m.RegisterType(span)
		m.RegisterType(&pgtype.Type{Name: "_" + spec.name, OID: spec.array, Codec: &pgtype.ArrayCodec{ElementType: ts}})
		m.RegisterType(&pgtype.Type{Name: "_" + spec.span, OID: spec.rangeArray, Codec: &pgtype.ArrayCodec{ElementType: span}})
	}
}

type timestampCodec struct{ pgtype.Codec }

func (c *timestampCodec) DecodeValue(m *pgtype.Map, oid uint32, format int16, src []byte) (any, error) {
	// pgx requires four year digits and checks leap days before converting
	// BC to astronomical years. Parse the clock in a leap year in both cases.
	year, restore := 0, false
	if format == pgtype.TextFormatCode && len(src) > 4 {
		bc := bytes.HasSuffix(src, []byte(" BC"))
		if n := bytes.IndexByte(src, '-'); n > 4 || (bc && n == 4) {
			y, err := strconv.Atoi(string(src[:n]))
			if err != nil || y > 294277 {
				return nil, fmt.Errorf("invalid timestamp year %q", src[:n])
			}
			if bc {
				y = 1 - y
				src = src[:len(src)-3]
			}
			year, restore = y, true
			src = append([]byte("2000"), src[n:]...)
		}
	}
	value, err := c.Codec.DecodeValue(m, oid, format, src)
	t, ok := value.(time.Time)
	if err != nil || !ok {
		return value, err
	}
	if restore {
		t = time.Date(year, t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	}
	// RFC3339 and the table layout would silently drop offset seconds.
	if _, offset := t.Zone(); offset%60 != 0 || t.Year() > 9999 {
		t = t.UTC()
	}
	return t, nil
}

type instantRangeCodec struct{ *pgtype.RangeCodec }

func (c *instantRangeCodec) DecodeValue(m *pgtype.Map, oid uint32, format int16, src []byte) (any, error) {
	value, err := c.RangeCodec.DecodeValue(m, oid, format, src)
	if err != nil || value == nil {
		return value, err
	}
	return rangeLiteral(value.(pgtype.Range[any]), c.ElementType.OID), nil
}

func rangeLiteral(r pgtype.Range[any], oid uint32) string {
	if r.LowerType == pgtype.Empty {
		return "empty"
	}
	bound := func(v any) string {
		if v == nil {
			return ""
		}
		if t, ok := v.(time.Time); ok {
			if oid == pgtype.TimestampOID {
				return t.Format("2006-01-02T15:04:05.999999")
			}
			return t.UTC().Format(time.RFC3339Nano)
		}
		return fmt.Sprint(v)
	}
	left, right := "(", ")"
	if r.LowerType == pgtype.Inclusive {
		left = "["
	}
	if r.UpperType == pgtype.Inclusive {
		right = "]"
	}
	return left + bound(r.Lower) + "," + bound(r.Upper) + right
}

type instantMultiRangeCodec struct {
	*pgtype.MultirangeCodec
	boundOID uint32
}

func (c *instantMultiRangeCodec) DecodeValue(m *pgtype.Map, oid uint32, format int16, src []byte) (any, error) {
	value, err := c.MultirangeCodec.DecodeValue(m, oid, format, src)
	if err != nil || value == nil {
		return value, err
	}
	ranges := value.(pgtype.Multirange[pgtype.Range[any]])
	parts := make([]string, len(ranges))
	for i, r := range ranges {
		parts[i] = rangeLiteral(r, c.boundOID)
	}
	return "{" + strings.Join(parts, ",") + "}", nil
}
