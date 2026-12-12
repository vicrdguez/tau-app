package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func locFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, src := range files {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCountRustLines(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      lineCounts
	}{
		{"comments and code on the same line", `//! doc with " */
/* outer
 /* nested */
 quotes '"' and // still comment
*/ fn f() {} // trailing
/* left */ fn g() {} /* right */
`, lineCounts{App: 2}},
		{"multiline strings keep blank and closing lines", `fn f() {
    let _ = r##"a "# // not a comment

/* literal */
"##;
    let _ = br#"quote " and };
"#;
    let _ = cr"/*
//";
    let _ = "escaped \"
// text\\
    ";
    let _ = b"//
    ";
}
`, lineCounts{App: 15}},
		{"escaped quotes, char delimiters, Unicode and lifetimes", `#[cfg(test)]
fn test<'a, 'β>(s: &'a str, t: &'β str) {
    'label: loop {
        let _ = ('"', '\'', '\\', b'}', '}', 'é', '\u{1F600}');
        break 'label;
    }
}
fn prod() {}`, lineCounts{App: 1, Test: 7}},
		{"token bounds, not end of line or indentation", `#[
    cfg /* comment */ (test,)
]
#[allow(unused)]
pub(crate) use crate::{
    a, b,
};
#[cfg(test)] fn single() {} fn same_line() {}
fn after() {}
#[cfg(test)]
mod inline {
    fn f() { let _ = "}"; }
}
#[cfg(not(test))]
fn not_test() {}
`, lineCounts{App: 3, Test: 12}},
		{"semicolon items with brace groups and function qualifiers", `#[cfg(test)]
const S: usize = {
    1
}
+ 2;
#[cfg(test)]
const fn f<const N: usize>() -> [u8; N]
where
    [u8; { 1 + 1 }]: Sized,
{
    [0; N]
}
const REAL: usize = 4;
`, lineCounts{App: 1, Test: 12}},
		{"associated items and attributes inside macros", `macro_rules! m { () => {
    #[cfg(test)] mod not_an_external_module;
} }
m! { #[cfg(test)] mod also_not_external; }
struct S;
impl S {
    #[cfg(test)]
    fn check() {}
    fn ordinary() {}
}
`, lineCounts{App: 8, Test: 2}},
		{"inner test cfg and comment-only lines", `#![cfg(test)]

// comment
fn check() {}
`, lineCounts{Test: 2}},
		{"CRLF and EOF", "fn f() { let _ = r\"first\r\n\r\n\"; }\r\n// last comment", lineCounts{App: 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := countLines(locFixture(t, map[string]string{"crates/demo/src/lib.rs": tc.src}))
			if err != nil {
				t.Fatal(err)
			}
			if r.Rust != tc.want || r.RustFiles != 1 || len(r.UnreachedRust) != 0 {
				t.Fatalf("Rust = %+v, reached %d, unreached %v; want %+v from one file", r.Rust, r.RustFiles, r.UnreachedRust, tc.want)
			}
		})
	}
}

func TestCountRustModuleTree(t *testing.T) {
	root := locFixture(t, map[string]string{
		"crates/demo/src/lib.rs": `#[cfg(test)] mod tests;
#[path = r#"sheet_tests.rs"#]
#[allow(unused)]
#[cfg(test)]
pub(crate) mod sheet;
mod prod;
mod shell {
    #[cfg(test)] mod testing;
    #[path = "elsewhere"] mod relocated {
        mod child;
    }
}
#[cfg(test)] #[path = "shared_source.rs"] mod test_alias;
#[path = "shared_source.rs"] mod shared;
fn after() {}
`,
		"crates/demo/src/tests.rs":                 "mod helper;\nfn t() {}",
		"crates/demo/src/tests/helper.rs":          "fn helper() {}",
		"crates/demo/src/sheet_tests.rs":           "mod path_child;\nfn s() {}",
		"crates/demo/src/path_child.rs":            "fn path_child() {}",
		"crates/demo/src/prod.rs":                  "mod child;\n#[path = \"side.rs\"] mod side;",
		"crates/demo/src/prod/child/mod.rs":        "mod nested;",
		"crates/demo/src/prod/child/nested.rs":     "fn nested() {}",
		"crates/demo/src/side.rs":                  "fn side() {}",
		"crates/demo/src/shared_source.rs":         "fn shared() {}",
		"crates/demo/src/shell/testing.rs":         "fn test() {}",
		"crates/demo/src/shell/elsewhere/child.rs": "fn relocated() {}",
		"crates/demo/src/main.rs":                  "fn main() {}",
		"crates/demo/src/bin/run.rs":               "mod run_support;\nfn main() {}",
		"crates/demo/src/bin/run_support/mod.rs":   "fn support() {}",
		"crates/demo/src/bin/tool/main.rs":         "mod helper;\nfn main() {}",
		"crates/demo/src/bin/tool/helper.rs":       "fn tool_helper() {}",
		"crates/demo/tests/integration.rs":         "mod support;\nfn exercise() {}",
		"crates/demo/tests/support/mod.rs":         "fn support() {}",
		"crates/demo/benches/check.rs":             "fn bench() {}",
		"crates/demo/examples/sample/main.rs":      "mod helper;\nfn main() {}",
		"crates/demo/examples/sample/helper.rs":    "fn example_helper() {}",
		"crates/demo/src/stray.rs":                 "fn stray() {}",
		"crates/demo/tests/sample/stray.rs":        "fn stray() {}",
		"crates/demo/target/generated.rs":          "fn generated() {}",
		"crates/other/src/lib.rs":                  "mod base;",
		"crates/other/src/base.rs":                 "// empty module",
		"tools/unrelated.rs":                       "fn unrelated() {}",
	})
	r, err := countLines(root)
	if err != nil {
		t.Fatal(err)
	}
	wantModules := map[string]lineCounts{
		"demo":          {App: 9, Test: 7},
		"demo/bin":      {App: 6},
		"demo/prod":     {App: 5},
		"demo/tests":    {Test: 6},
		"demo/sheet":    {Test: 3},
		"demo/shared":   {App: 1},
		"demo/shell":    {App: 1, Test: 1},
		"demo/benches":  {Test: 1},
		"demo/examples": {Test: 3},
		"other":         {App: 1},
		"other/base":    {},
	}
	wantCrates := map[string]lineCounts{"demo": {App: 22, Test: 21}, "other": {App: 1}}
	wantUnreached := []string{"crates/demo/src/stray.rs", "crates/demo/tests/sample/stray.rs"}
	if r.Rust != (lineCounts{App: 23, Test: 21}) || r.RustFiles != 24 {
		t.Errorf("Rust = %+v in %d files; want 23 app / 21 test in 24 files", r.Rust, r.RustFiles)
	}
	if !reflect.DeepEqual(r.RustCrates, wantCrates) {
		t.Errorf("RustCrates = %v; want %v", r.RustCrates, wantCrates)
	}
	if !reflect.DeepEqual(r.RustModules, wantModules) {
		t.Errorf("RustModules = %v; want %v", r.RustModules, wantModules)
	}
	if !reflect.DeepEqual(r.UnreachedRust, wantUnreached) {
		t.Errorf("UnreachedRust = %v; want %v", r.UnreachedRust, wantUnreached)
	}
}

func TestCountRustNestedTestModule(t *testing.T) {
	r, err := countLines(locFixture(t, map[string]string{
		"crates/demo/src/lib.rs": `#[cfg(test)]
mod inline {
    mod deeper {
        mod r#type;
    }
    #[path = "alternate.rs"] mod other;
}
#[cfg(not(test))] mod ordinary;
`,
		"crates/demo/src/inline/deeper/type.rs": "fn f() {}",
		"crates/demo/src/inline/alternate.rs":   "fn a() {}",
		"crates/demo/src/ordinary.rs":           "fn b() {}",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if r.Rust != (lineCounts{App: 2, Test: 9}) || r.RustFiles != 4 || len(r.UnreachedRust) != 0 {
		t.Fatalf("Rust = %+v in %d files, unreached %v; want 2 app / 9 test in 4 files", r.Rust, r.RustFiles, r.UnreachedRust)
	}
}

func TestCountGoLines(t *testing.T) {
	for _, tc := range []struct {
		name, file, src string
		want            lineCounts
	}{
		{"physical raw string lines and explicit semicolon", "app.go", "package app // trailing\r\n\r\nvar s = `// literal\r\n\r\n/* literal */\r\n`\r\nvar q = \"/* \\\" */\"\r\nfunc f() {\r\n;\r\n}", lineCounts{App: 9}},
		{"multiline comment and scanner semicolons", "app.go", "package app\nvar _ = 1 /*\n\n*/\n// final", lineCounts{App: 2}},
		{"line directive is not a physical line number", "app.go", "package app\n//line shifted.go:200\nvar x = 1\n", lineCounts{App: 2}},
		{"test suffix", "app_test.go", "package app_test\n// comment\n", lineCounts{Test: 1}},
		{"e2e", "app.go", "//go:build e2e\n\npackage app\n", lineCounts{Test: 1}},
		{"not e2e", "app.go", "//go:build !e2e\n\npackage app\n", lineCounts{App: 1}},
		{"requires e2e with other tags", "app.go", "//go:build (darwin || !race) && e2e\n\npackage app\n", lineCounts{Test: 1}},
		{"only one satisfiable branch", "app.go", "//go:build (other && !other) || e2e\n\npackage app\n", lineCounts{Test: 1}},
		{"e2e optional", "app.go", "//go:build darwin || e2e\n\npackage app\n", lineCounts{App: 1}},
		{"unsatisfiable is not e2e", "app.go", "//go:build e2e && !e2e\n\npackage app\n", lineCounts{App: 1}},
		{"legacy constraint", "app.go", "// +build e2e,darwin other\n// +build !other\n\npackage app\n", lineCounts{Test: 1}},
		{"legacy needs blank line", "app.go", "// +build e2e\npackage app\n", lineCounts{App: 1}},
		{"modern overrides legacy", "app.go", "//go:build !e2e\n// +build e2e\n\npackage app\n", lineCounts{App: 1}},
		{"directives inside a block comment", "app.go", "/*\n//go:build e2e\n*/\npackage app\n", lineCounts{App: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := countLines(locFixture(t, map[string]string{"go/internal/app/" + tc.file: tc.src}))
			if err != nil {
				t.Fatal(err)
			}
			if r.Go != tc.want || !reflect.DeepEqual(r.GoPackages, map[string]lineCounts{"go/internal/app": tc.want}) {
				t.Fatalf("Go = %+v, packages %v; want %+v from go/internal/app", r.Go, r.GoPackages, tc.want)
			}
		})
	}
}

func TestCountGoScope(t *testing.T) {
	r, err := countLines(locFixture(t, map[string]string{
		"go/internal/app/main.go":             "package app",
		"go/internal/app/main_test.go":        "package app_test",
		"go/internal/app/build_darwin.go":     "package app",
		"go/internal/app/generated_test.go":   "// License\n\n// Code generated by a tool. DO NOT EDIT.\n\npackage app",
		"go/internal/app/not_generated.go":    "package app\n// Code generated by a tool. DO NOT EDIT.\nvar _ = 1",
		"go/internal/app/testdata/invalid.go": "not Go",
		"go/internal/app/vendor/a/invalid.go": "not Go",
		"go/README.md":                        "not Go",
		"design/embed.go":                     "package design",
		"design/invalid.go":                   "not Go",
		"tools/build-report/main.go":          "not app Go",
		"outside.go":                          "not app Go",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]lineCounts{"go/internal/app": {App: 4, Test: 1}, "design": {App: 1}}
	if r.Go != (lineCounts{App: 5, Test: 1}) || !reflect.DeepEqual(r.GoPackages, want) {
		t.Fatalf("Go = %+v, packages %v; want 5 app / 1 test, packages %v", r.Go, r.GoPackages, want)
	}
}

func TestCountLinesErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		path  string
	}{
		{"missing module", map[string]string{"crates/demo/src/lib.rs": "mod missing;"}, "crates/demo/src/lib.rs"},
		{"ambiguous module", map[string]string{"crates/demo/src/lib.rs": "mod m;", "crates/demo/src/m.rs": "", "crates/demo/src/m/mod.rs": ""}, "crates/demo/src/lib.rs"},
		{"unterminated Rust comment", map[string]string{"crates/demo/src/lib.rs": "/* /* */"}, "crates/demo/src/lib.rs"},
		{"unterminated Go string", map[string]string{"go/main.go": "package main\nvar x = `"}, "go/main.go"},
		{"bad Go constraint", map[string]string{"go/main.go": "//go:build e2e &&\n\npackage main\n"}, "go/main.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := countLines(locFixture(t, tc.files))
			if err == nil || !strings.Contains(err.Error(), tc.path) {
				t.Fatalf("error = %v; want error identifying %s", err, tc.path)
			}
		})
	}
	t.Run("missing checkout", func(t *testing.T) {
		if _, err := countLines(filepath.Join(t.TempDir(), "missing")); err == nil {
			t.Fatal("missing checkout was counted as empty")
		}
	})
}
