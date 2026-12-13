package client

import (
	"strings"
	"testing"
)

func TestOptionsExposeOpaqueValueAndSafeSchemaInSchemaOrder(t *testing.T) {
	in := []byte(`{"items":[{"extension":"w1","schema":{"required":["nested"],"properties":{"z":{"type":"string","format":"secret","default":"private-default","enum":["private-choice"],"description":"API token"},"nested":{"type":"object","properties":{"count":{"type":"number"}},"default":{"count":2}},"a":{"type":"array"}}},"value":{"z":"private-value","nested":{"count":9007199254740993},"a":["one",false]}}]}`)
	out, err := decodeOptions("demo", in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Options) != 3 {
		t.Fatalf("got %d rows", len(out.Options))
	}
	z, nested, a := out.Options[0], out.Options[1], out.Options[2]
	if z.Key.Name != "z" || nested.Key.Name != "nested" || a.Key.Name != "a" || !nested.Required {
		t.Fatalf("lost schema order or required flag: %+v", out.Options)
	}
	if z.Value.Kind != MissingScalar || z.Default.Kind != MissingScalar || z.ValueJSON != "" || z.DefaultJSON != "" || strings.Contains(z.SchemaJSON, "private-") || !strings.Contains(z.SchemaJSON, "secret") {
		t.Fatalf("unsafe secret projection: %+v", z)
	}
	if nested.ValueJSON != `{"count":9007199254740993}` || nested.DefaultJSON != `{"count":2}` ||
		a.ValueJSON != `["one",false]` || !strings.Contains(nested.SchemaJSON, `"properties"`) {
		t.Fatalf("lost opaque value, default, or schema: nested=%+v array=%+v", nested, a)
	}
}
