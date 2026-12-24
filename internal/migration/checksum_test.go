package migration

import "testing"

func TestChecksum(t *testing.T) {
	a := Checksum("CREATE TABLE t (id int);")
	if a != Checksum("CREATE TABLE t (id int);") {
		t.Error("checksum must be deterministic")
	}
	if a != Checksum("CREATE TABLE t (id int);  \r\n") {
		t.Error("trailing whitespace / CRLF should normalize to the same checksum")
	}
	if a == Checksum("CREATE TABLE t (id bigint);") {
		t.Error("different SQL must yield a different checksum")
	}
	if len(a) != 64 {
		t.Errorf("checksum length = %d, want 64", len(a))
	}
}

func TestChecksumLiteralWhitespace(t *testing.T) {
	// Whitespace inside a literal is data and must affect the checksum.
	if Checksum("insert into t values ('abc \ndef');") == Checksum("insert into t values ('abc\ndef');") {
		t.Error("trailing space inside a string literal must change the checksum")
	}
	withSpace := "create function f() returns void as $$\n  select 1; \n$$ language sql;"
	noSpace := "create function f() returns void as $$\n  select 1;\n$$ language sql;"
	if Checksum(withSpace) == Checksum(noSpace) {
		t.Error("trailing space inside a dollar-quoted body must change the checksum")
	}
}

func TestChecksumPreservesLiteralLineEndings(t *testing.T) {
	for _, quote := range []string{"'", "$$", "$tag$"} {
		sql := func(end string) string { return "select " + quote + "a" + end + "b" + quote }
		if Checksum(sql("\n")) == Checksum(sql("\r\n")) || Checksum(sql("\n")) == Checksum(sql("\r")) {
			t.Fatal(quote)
		}
	}
}
