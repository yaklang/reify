package native

import "testing"

func TestR4ParseTableFieldCSTR(t *testing.T) {
	field, err := parseTableField("name:ptr:cstr@8")
	if err != nil {
		t.Fatal(err)
	}
	if field.Name != "name" || field.Type != "ptr:cstr" || field.Offset != 8 || field.Size != 8 {
		t.Fatalf("field=%+v", field)
	}
	if _, err := parseTableField("name:not-a-type@0"); err == nil {
		t.Fatal("unknown type accepted")
	}
}
