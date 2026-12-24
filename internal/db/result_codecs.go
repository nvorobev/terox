package db

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Results use the simple protocol. Keep PostgreSQL literals for bit strings
// and ranges instead of leaking pgx structs or converting bit strings to JSON
// numbers. Register both OIDs: the default array codec retains its old element.
func registerResultCodecs(c *pgx.Conn) {
	m := c.TypeMap()
	register := func(oid, array uint32, codec pgtype.Codec) {
		t, _ := m.TypeForOID(oid)
		elem := &pgtype.Type{Name: t.Name, OID: oid, Codec: codec}
		m.RegisterType(elem)
		m.RegisterType(&pgtype.Type{Name: "_" + t.Name, OID: array, Codec: &pgtype.ArrayCodec{ElementType: elem}})
	}
	register(pgtype.ByteaOID, pgtype.ByteaArrayOID, byteaCodec{})
	literal := pgtype.TextCodec{}
	register(pgtype.BitOID, pgtype.BitArrayOID, literal)
	register(pgtype.VarbitOID, pgtype.VarbitArrayOID, literal)
	register(pgtype.Int4rangeOID, pgtype.Int4rangeArrayOID, literal)
	register(pgtype.Int8rangeOID, pgtype.Int8rangeArrayOID, literal)
	register(pgtype.NumrangeOID, pgtype.NumrangeArrayOID, literal)
	register(pgtype.DaterangeOID, pgtype.DaterangeArrayOID, literal)
	register(pgtype.Int4multirangeOID, pgtype.Int4multirangeArrayOID, literal)
	register(pgtype.Int8multirangeOID, pgtype.Int8multirangeArrayOID, literal)
	register(pgtype.NummultirangeOID, pgtype.NummultirangeArrayOID, literal)
	register(pgtype.DatemultirangeOID, pgtype.DatemultirangeArrayOID, literal)

	// pgx expects ISO dates and postgres intervals. Do not change DateStyle:
	// it also controls how the server interprets ambiguous input dates.
	status := c.PgConn().ParameterStatus
	if style := status("IntervalStyle"); style != "" && style != "postgres" {
		register(pgtype.IntervalOID, pgtype.IntervalArrayOID, literal)
	}
	if style := status("DateStyle"); style != "" && !strings.HasPrefix(style, "ISO") {
		register(pgtype.DateOID, pgtype.DateArrayOID, literal)
		register(pgtype.TimestampOID, pgtype.TimestampArrayOID, literal)
		register(pgtype.TimestamptzOID, pgtype.TimestamptzArrayOID, literal)
		register(pgtype.TsrangeOID, pgtype.TsrangeArrayOID, literal)
		register(pgtype.TstzrangeOID, pgtype.TstzrangeArrayOID, literal)
		register(pgtype.TsmultirangeOID, pgtype.TsmultirangeArrayOID, literal)
		register(pgtype.TstzmultirangeOID, pgtype.TstzmultirangeArrayOID, literal)
	} else {
		multi := func(rangeOID, boundOID uint32) *instantMultiRangeCodec {
			span, _ := m.TypeForOID(rangeOID)
			return &instantMultiRangeCodec{&pgtype.MultirangeCodec{ElementType: span}, boundOID}
		}
		register(pgtype.TsmultirangeOID, pgtype.TsmultirangeArrayOID, multi(pgtype.TsrangeOID, pgtype.TimestampOID))
		register(pgtype.TstzmultirangeOID, pgtype.TstzmultirangeArrayOID, multi(pgtype.TstzrangeOID, pgtype.TimestamptzOID))
	}
}

// pgx accepts only hex bytea text. Escape format uses doubled backslashes
// and three octal digits; both formats must yield the same exported bytes.
type byteaCodec struct{ pgtype.ByteaCodec }

func (c byteaCodec) DecodeValue(m *pgtype.Map, oid uint32, format int16, src []byte) (any, error) {
	if src == nil || format != pgtype.TextFormatCode || bytes.HasPrefix(src, []byte(`\x`)) {
		return c.ByteaCodec.DecodeValue(m, oid, format, src)
	}
	out := make([]byte, 0, len(src))
	for i := 0; i < len(src); i++ {
		if src[i] != '\\' {
			out = append(out, src[i])
			continue
		}
		i++
		if i < len(src) && src[i] == '\\' {
			out = append(out, '\\')
			continue
		}
		if i+2 >= len(src) || src[i] < '0' || src[i] > '3' || src[i+1] < '0' || src[i+1] > '7' || src[i+2] < '0' || src[i+2] > '7' {
			return nil, fmt.Errorf("invalid bytea escape at offset %d", i-1)
		}
		out = append(out, (src[i]-'0')<<6|(src[i+1]-'0')<<3|(src[i+2]-'0'))
		i += 2
	}
	return out, nil
}
