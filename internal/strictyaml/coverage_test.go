package strictyaml

import "testing"

func TestCoverageSingleDocument(t *testing.T) {
	for _, s := range []string{"unknown: x", "name: [", "name: a\n---\nname: b", "name: a\n---\n[", "name: a\nname: b"} {
		var got struct{ Name string }
		if err := Decode([]byte(s), &got); err == nil {
			t.Error(s)
		}
	}
	var got struct{ Name string }
	if err := Decode(nil, &got); err != nil {
		t.Fatal(err)
	}
	if err := Decode([]byte("name: ok"), &got); err != nil || got.Name != "ok" {
		t.Fatal(got, err)
	}
}
