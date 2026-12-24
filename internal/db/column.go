package db

import (
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"
)

// Column describes a PostgreSQL result column, including its type modifier.
type Column struct {
	Name           string `json:"name"`
	DataTypeOID    uint32 `json:"type_oid"`
	TypeModifier   int32  `json:"typmod"`
	TypeName       string `json:"type_name"`
	Format         int16  `json:"format"`
	SourceTableOID uint32 `json:"source_table_oid,omitempty"`
	SourceAttr     int16  `json:"source_attr,omitempty"`
	Occurrence     int    `json:"occurrence"`
	Synthetic      bool   `json:"synthetic,omitempty"`
}

const (
	oidBPChar      = 1042
	oidVarchar     = 1043
	oidNumeric     = 1700
	oidTime        = 1083
	oidTimestamp   = 1114
	oidTimestamptz = 1184
	oidTimetz      = 1266
	oidInterval    = 1186
	oidBit         = 1560
	oidVarbit      = 1562
)

var (
	typeMapOnce sync.Once
	typeMap     *pgtype.Map
)

func typeNameMap() *pgtype.Map {
	typeMapOnce.Do(func() { typeMap = pgtype.NewMap() })
	return typeMap
}

// TypeName formats a PostgreSQL type from its OID and type modifier.
func TypeName(oid uint32, typmod int32) string {
	// An array's type modifier describes the elements, not the array.
	if typmod >= 0 {
		if t, ok := typeNameMap().TypeForOID(oid); ok {
			if a, ok := t.Codec.(*pgtype.ArrayCodec); ok {
				return TypeName(a.ElementType.OID, typmod) + "[]"
			}
		}
	}
	return baseTypeName(oid) + typmodSuffix(oid, typmod)
}

func baseTypeName(oid uint32) string {
	if oid == 0 {
		return "unknown"
	}
	if t, ok := typeNameMap().TypeForOID(oid); ok && t.Name != "" {
		return t.Name
	}
	return fmt.Sprintf("oid:%d", oid)
}

func typmodSuffix(oid uint32, typmod int32) string {
	if typmod < 0 {
		return ""
	}
	switch oid {
	case oidVarchar, oidBPChar:
		if typmod >= 4 {
			return fmt.Sprintf("(%d)", typmod-4)
		}
	case oidNumeric:
		if typmod >= 4 {
			t := typmod - 4
			prec := (t >> 16) & 0xFFFF
			// PG15+ encodes negative scales in the low 11 bits.
			scale := ((t & 0x7ff) ^ 0x400) - 0x400
			if scale == 0 {
				return fmt.Sprintf("(%d)", prec)
			}
			return fmt.Sprintf("(%d,%d)", prec, scale)
		}
	case oidInterval:
		// The upper half is a field mask; 0xffff means unspecified precision.
		fields := intervalFields[typmod>>16]
		if precision := typmod & 0xffff; precision != 0xffff {
			return fmt.Sprintf("%s(%d)", fields, precision)
		}
		return fields
	case oidTime, oidTimestamp, oidTimestamptz, oidTimetz, oidBit, oidVarbit:
		return fmt.Sprintf("(%d)", typmod)
	}
	return ""
}

var intervalFields = map[int32]string{
	4: " year", 2: " month", 6: " year to month",
	8: " day", 1024: " hour", 2048: " minute", 4096: " second",
	1032: " day to hour", 3080: " day to minute", 7176: " day to second",
	3072: " hour to minute", 7168: " hour to second", 6144: " minute to second",
}
