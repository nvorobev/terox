package sqlsplit

import (
	"strings"
	"testing"
)

func TestContinuedPostgresEscapeLiteral(t *testing.T) {
	for _, gap := range []string{"\n", " \r\n\t", " -- keep\n "} {
		q := "select E'a'" + gap + "'b\\'c;:hidden' as value"
		parts := Split(q + "; select :real")
		if len(parts) != 2 || parts[0] != q || parts[1] != "select :real" {
			t.Errorf("split: %q", parts)
		}
		for _, mask := range []string{Mask(q), MaskKeepQuoted(q)} {
			if strings.Contains(mask, "hidden") || !strings.HasSuffix(mask, " as value") {
				t.Errorf("mask: %q", mask)
			}
		}
	}
}
