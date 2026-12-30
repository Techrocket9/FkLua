package debugmap

import (
	"strings"
	"testing"

	"github.com/Techrocket9/fklua/internal/debugmap/dwarftest"
	"github.com/Techrocket9/fklua/internal/luagen"
	"github.com/Techrocket9/fklua/internal/wasm"
)

// mapOf builds the map of a module whose DWARF is units, and returns each
// function's src by name.
func mapOf(t *testing.T, units ...dwarftest.Unit) map[string]string {
	t.Helper()
	m, err := wasm.Decode(dwarftest.Module(units...))
	if err != nil {
		t.Fatalf("the fixture is not wasm: %v", err)
	}
	var spans []luagen.FuncSpan
	for i, f := range m.Funcs {
		spans = append(spans, luagen.FuncSpan{Name: f.Name, Index: f.Index, Start: i + 1, End: i + 1})
	}
	out := map[string]string{}
	for _, f := range Build("fk_module.lua", spans, 0, m).Functions {
		if f.Src == "" {
			t.Errorf("%s has no source position, so it tests nothing", f.Name)
		}
		if f.Line == 0 {
			t.Errorf("%s lost its line", f.Name)
		}
		raw := f.Name
		if f.Mangled != "" {
			raw = f.Mangled
		}
		out[raw] = f.Src
	}
	return out
}

// A TinyGo guest built from sibling checkouts, the module cache and a Homebrew
// toolchain, which is where a real one's files come from. Every path is invented.
func goGuest(home, tinygo, sep string) []dwarftest.Unit {
	at := func(parts ...string) string { return strings.Join(parts, sep) }
	guest := at(home, "code", "my-mod", ".worktrees", "secret-feature", "guest", "go")
	lib := at(home, "code", "FkLua", "guest", "go")
	cache := at(home, "go", "pkg", "mod")
	std := at(cache, "golang.org", "toolchain@v0.0.1-go1.26.6.linux-amd64", "src")
	return []dwarftest.Unit{
		{Name: "<unknown>", Producer: "TinyGo", Funcs: []dwarftest.Func{
			{Name: "main.onTick#wasmexport", File: at(guest, "main.go"), Line: 77},
			{Name: "(*main.state).step$1", File: at(guest, "state.go"), Line: 12},
			{Name: "(*example.com/my-mod/guest/plan.List[example.com/other/thing.T]).Push",
				File: at(guest, "plan", "list.go"), Line: 9},
			{Name: "github.com/Techrocket9/fklua/guest/go/fkgc.step", File: at(lib, "fkgc", "heap.go"), Line: 5},
			{Name: "github.com/Some/Lib/sub.F", File: at(cache, "github.com", "!some", "!lib@v1.2.3", "sub", "f.go"), Line: 4},
			{Name: "gopkg.in/yaml.v3.Parse", File: at(cache, "gopkg.in", "yaml.v3@v3.0.1", "yaml.go"), Line: 8},
			{Name: "strconv.Itoa", File: at(std, "strconv", "itoa.go"), Line: 30},
		}},
		{Name: "<unknown>", Producer: "TinyGo", Funcs: []dwarftest.Func{
			{Name: "runtime.alloc", File: at(tinygo, "src", "runtime", "gc_blocks.go"), Line: 3},
		}},
		// Compiled by clang, once, from wherever the developer was standing.
		{Name: at(tinygo, "lib", "wasi-libc", "string", "memcpy.c"), CompDir: at(home, "code"),
			Producer: "clang version 20.1.1", Funcs: []dwarftest.Func{
				{Name: "memcpy", File: at(tinygo, "lib", "wasi-libc", "string", "memcpy.c"), Line: 5},
			}},
		{Name: at(home, "code", "private", "odd.c"), CompDir: at(home, "code"),
			Producer: "clang version 20.1.1", Funcs: []dwarftest.Func{
				{Name: "odd", File: at(home, "code", "private", "odd.c"), Line: 2},
			}},
	}
}

var goGuestWant = map[string]string{
	"main.onTick#wasmexport": "main.go",
	"(*main.state).step$1":   "state.go",
	"(*example.com/my-mod/guest/plan.List[example.com/other/thing.T]).Push": "example.com/my-mod/guest/plan/list.go",
	"github.com/Techrocket9/fklua/guest/go/fkgc.step":                       "github.com/Techrocket9/fklua/guest/go/fkgc/heap.go",
	"github.com/Some/Lib/sub.F":                                             "github.com/Some/Lib@v1.2.3/sub/f.go",
	"gopkg.in/yaml.v3.Parse":                                                "gopkg.in/yaml.v3@v3.0.1/yaml.go",
	"strconv.Itoa":                                                          "strconv/itoa.go",
	"runtime.alloc":                                                         "tinygo/src/runtime/gc_blocks.go",
	"memcpy":                                                                "tinygo/lib/wasi-libc/string/memcpy.c",
	"odd":                                                                   ".../odd.c",
}

// A Rust guest at the scaffold's debug = "line-tables-only".
func rustGuest(home, sep string) []dwarftest.Unit {
	at := func(parts ...string) string { return strings.Join(parts, sep) }
	const hash = "/rustc/8bab26f4f68e0e26f0bb7960be334d5b520ea452"
	ws := at(home, "code", "my-mod", ".worktrees", "secret-feature", "guest", "rust")
	fk := at(home, "code", "FkLua", "guest", "rust", "fk")
	link := at(home, "links", "FkLua", "guest", "rust", "fk")
	cargo := at(home, ".cargo")
	registry := at(cargo, "registry", "src", "index.crates.io-1949cf8c6b5b557f")
	git := at(cargo, "git", "checkouts", "lib-9ac34ebbcf58d08d", "19992c9", "rust")
	unit := func(root, crate, dir string, funcs ...dwarftest.Func) dwarftest.Unit {
		for i := range funcs {
			funcs[i].LineTable, funcs[i].Line = true, 10+i
		}
		return dwarftest.Unit{Name: root + "/@/" + crate + ".197ad1512b40760c-cgu.0",
			CompDir: dir, Producer: "clang LLVM (rustc version 1.97.1)", Funcs: funcs}
	}
	return []dwarftest.Unit{
		// The guest crate, with code from other crates instantiated into it --
		// which is how a path outside its own comp_dir reaches a unit, and here
		// it does so before the unit that explains the path.
		unit(at("my-guest", "src", "lib.rs"), "my_guest", ws,
			dwarftest.Func{Name: "own", File: at("my-guest", "src", "tick.rs")},
			dwarftest.Func{Name: "from_fk", File: at(fk, "src", "lib.rs")},
			dwarftest.Func{Name: "from_std", File: hash + "/library/core/src/option.rs"},
			dwarftest.Func{Name: "from_rust_src", File: at(home, ".rustup", "toolchains", "stable", "lib",
				"rustlib", "src", "rust", "library", "alloc", "src", "vec.rs")},
			dwarftest.Func{Name: "from_std_dep", File: "/rust/deps/hashbrown-0.15.2/src/map.rs"},
			dwarftest.Func{Name: "from_nowhere", File: at(home, "code", "private", "gen.rs")}),
		// A path dependency outside the workspace, reached through a symlink.
		unit(at(link, "src", "lib.rs"), "fk", fk,
			dwarftest.Func{Name: "in_fk", File: at("src", "scratch.rs")},
			dwarftest.Func{Name: "in_fk_by_link", File: at(link, "src", "lib.rs")}),
		unit(at(registry, "md-5-0.10.6", "src", "lib.rs"), "md5", at(registry, "md-5-0.10.6"),
			dwarftest.Func{Name: "in_registry", File: at("src", "lib.rs")}),
		unit(at(git, "src", "lib.rs"), "lib", git,
			dwarftest.Func{Name: "in_git", File: at("src", "plan.rs")}),
	}
}

var rustGuestWant = map[string]string{
	"own":           "my-guest/src/tick.rs",
	"from_fk":       "fk/src/lib.rs",
	"from_std":      "library/core/src/option.rs",
	"from_rust_src": "library/alloc/src/vec.rs",
	"from_std_dep":  "hashbrown@0.15.2/src/map.rs",
	"from_nowhere":  ".../gen.rs",
	"in_fk":         "fk/src/scratch.rs",
	"in_fk_by_link": "fk/src/lib.rs",
	"in_registry":   "md-5@0.10.6/src/lib.rs",
	"in_git":        "lib@19992c9/rust/src/plan.rs",
}

// THE MAP SHIPS TO EVERY PLAYER, so what it says about a file has to be true of
// the source and silent about the machine. Both languages, and both families of
// path: the wasm may well have been built on Windows.
func TestAFileIsNamedByItsModuleAndNeverByItsPath(t *testing.T) {
	for _, tc := range []struct {
		name  string
		units []dwarftest.Unit
		want  map[string]string
	}{
		{"go", goGuest("/home/dev", "/opt/homebrew/Cellar/tinygo/0.41.1", "/"), goGuestWant},
		{"go on windows", goGuest(`C:\Users\dev`, `C:\tools\tinygo`, `\`), goGuestWant},
		{"rust", rustGuest("/home/dev", "/"), rustGuestWant},
		{"rust on windows", rustGuest(`C:\Users\dev`, `\`), rustGuestWant},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mapOf(t, tc.units...)
			for name, want := range tc.want {
				if got[name] != want {
					t.Errorf("%s: src %q, want %q", name, got[name], want)
				}
			}
			if len(got) != len(tc.want) {
				t.Errorf("%d functions mapped, want %d: %v", len(got), len(tc.want), got)
			}
		})
	}
}

// The crate at a workspace's own root is named by the crate, because its path
// inside the workspace is a bare src/lib.rs like every other such crate's.
func TestACrateAtTheWorkspaceRootIsNamed(t *testing.T) {
	got := mapOf(t, dwarftest.Unit{Name: "src/lib.rs/@/my_mod.197ad1512b40760c-cgu.0",
		CompDir: "/home/dev/code/my-mod", Producer: "clang LLVM (rustc version 1.97.1)",
		Funcs: []dwarftest.Func{{Name: "tick", File: "src/lib.rs", Line: 4, LineTable: true}}})
	if got["tick"] != "my_mod/src/lib.rs" {
		t.Errorf("src = %q, want my_mod/src/lib.rs", got["tick"])
	}
}

// A package every function of which was inlined away still explains its
// directory, and nothing else in the binary does.
func TestAnInlinedAwayFunctionStillNamesItsPackage(t *testing.T) {
	n := newPathNames()
	n.function("example.com/lib.gone", "/home/dev/code/checkout/a.go")
	if got := n.of("/home/dev/code/checkout/b.go"); got != "example.com/lib/b.go" {
		t.Errorf("src = %q", got)
	}
}

// A path is only ever shortened by something the binary said about it. Each of
// these looks enough like a known layout to be trimmed by a looser rule, and
// each would then publish a piece of somebody's directory tree.
func TestAnUnexplainedPathIsCutToItsFileName(t *testing.T) {
	n := newPathNames()
	// A unit whose directory is the filesystem root, or a drive's.
	n.root("/", "")
	n.root("C:", "")
	// A package's own directory does not speak for the ones below it.
	n.function("example.com/lib.F", "/home/dev/lib/f.go")
	for _, p := range []string{
		"/home/dev/x.go",
		"/home/dev/lib/nested/x.go",
		"/home/dev/git/checkouts/secret/project/x.go",
		"/home/dev/registry/src/secret/project-1.0.0/x.go",
		"C:/Users/dev/x.go",
		`C:\Users\dev\x.go`,
		`\\server\share\x.go`,
		"../../home/dev/x.go",
	} {
		if got := n.of(p); got != ".../x.go" {
			t.Errorf("%q became %q, want .../x.go", p, got)
		}
	}
	// A name that was never a location is left alone.
	for _, p := range []string{"", "gen/x.go", "x.go"} {
		if got := n.of(p); got != p {
			t.Errorf("%q became %q", p, got)
		}
	}
}

// Which functions a package can be read out of, and which only look like it.
func TestTheImportPathInAFunctionName(t *testing.T) {
	for name, want := range map[string]string{
		"main.main":                         "main",
		"main.init#1":                       "main",
		"main.run$1$2":                      "main",
		"(main.T).M$bound":                  "main",
		"(*a.b/c.T).M":                      "a.b/c",
		"a.b/c.v2.F":                        "a.b/c.v2",
		"a/b.Map[a/c.K,func(int) d.V]":      "a/b",
		"(*a/b.Map[a/c.K]).Get":             "a/b",
		"memcpy":                            "",
		"":                                  "",
		"interface:{Error:func:{}}.Error$i": "",
		"(struct{a/b.T}).M":                 "",
	} {
		if got := goPackage(name); got != want {
			t.Errorf("%q is in %q, want %q", name, got, want)
		}
	}
}

// The version comes from the module cache's own spelling and from nothing that
// only resembles it.
func TestTheVersionComesFromTheModuleCache(t *testing.T) {
	for _, tc := range []struct{ pkg, dir, want string }{
		{"a.b/C/d", "/home/dev/go/pkg/mod/a.b/!c@v1.2.3/d", "a.b/C@v1.2.3/d"},
		{"a.b/C", "/somewhere/else/a.b/!c@v1.0.0-!r!c1", "a.b/C@v1.0.0-RC1"},
		{"a.b/c", "/home/dev/a.b/c", "a.b/c"},
		{"a.b/c", "/home/dev/me@work/c", "a.b/c"},
		{"strconv", "/home/dev/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.26.6/src/strconv", "strconv"},
	} {
		if got := withVersion(tc.pkg, tc.dir); got != tc.want {
			t.Errorf("%s in %s: %q, want %q", tc.pkg, tc.dir, got, tc.want)
		}
	}
}
