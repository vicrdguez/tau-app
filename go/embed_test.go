package tau_test

import (
	"bytes"
	"io/fs"
	"os"
	"testing"

	"tau/design"
)

func TestEmbeddedDesignResources(t *testing.T) {
	originals := os.DirFS("../design")
	check := func(t *testing.T, name string, got []byte) {
		t.Helper()
		want, err := fs.ReadFile(originals, name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("embedded %s differs from the original", name)
		}
	}

	for _, resource := range []struct {
		name string
		data []byte
	}{
		{"keymap.toml", design.Keymap},
		{"tokens.json", design.Tokens},
		{"fixture.json", design.Fixture},
	} {
		t.Run(resource.name, func(t *testing.T) {
			check(t, resource.name, resource.data)
		})
	}

	brand, err := fs.Glob(originals, "brand/*.svg")
	if err != nil {
		t.Fatal(err)
	}
	if len(brand) == 0 {
		t.Fatal("no original brand SVGs found")
	}
	for _, name := range brand {
		t.Run(name, func(t *testing.T) {
			got, err := design.Brand.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			check(t, name, got)
		})
	}
}
