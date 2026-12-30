package debugmap

import (
	"debug/dwarf"
	"path"
	"regexp"
	"strings"
)

// pathNames turns the source paths a toolchain wrote into DWARF into names that
// say nothing about the machine that did the build.
//
// THE MAP SHIPS IN THE MOD, so an absolute path in it publishes the author's
// account name and folder layout to every player. What replaces one is the
// spelling `go build -trimpath` uses, for its reason: a file is named by the
// module it belongs to and its path inside it, which is what a developer
// recognises and what keeps two files both called heap.go apart.
//
//	main.go                                            package main, by file name
//	example.com/my-mod/guest/plan/plan.go              any other Go package
//	example.com/lib@v1.2.3/lib.go                      the same, from the module cache
//	strconv/itoa.go                                    Go's standard library
//	tinygo/src/runtime/gc_blocks.go                    TinyGo's own tree
//	my-guest/src/lib.rs                                a Rust workspace member
//	fkgc/src/heap.rs                                   a Rust path dependency
//	itoa@1.0.11/src/lib.rs, lib@19992c9/src/lib.rs     cargo's registry and git caches
//	library/core/src/option.rs                         Rust's standard library
//	.../odd.c                                          anything else
//
// NOTHING HERE IS GUESSED AND NOTHING IS READ OFF THIS MACHINE. Each name comes
// from what the binary itself says: TinyGo writes a function's import path into
// its DW_AT_name and rustc writes the crate into the unit's. So one wasm gives
// one map wherever it is packaged, and a path the binary does not explain is cut
// to its file name rather than trimmed to something plausible.
type pathNames struct {
	// tinygo is the root of the TinyGo installation, found as the tree its
	// runtime package came from. Its C library sits under the same root and has
	// no import path to be named by.
	tinygo string
	// packages maps a Go package's directory to its import path. An exact
	// directory and never a subtree: the directory below may be another module.
	packages map[string]string
	// roots maps a directory to the name that replaces it for everything under
	// it. Empty means "relative to here".
	roots map[string]string
}

func newPathNames() *pathNames {
	return &pathNames{packages: map[string]string{}, roots: map[string]string{}}
}

// unit records what a compilation unit says about its own sources.
func (n *pathNames) unit(e *dwarf.Entry) {
	name, _ := e.Val(dwarf.AttrName).(string)
	dir, _ := e.Val(dwarf.AttrCompDir).(string)
	dir = cleanPath(dir)

	// rustc names a unit "<crate root file>/@/<crate>.<hash>-cgu.<n>".
	file, crate, isRust := strings.Cut(slashed(name), "/@/")
	crate, _, _ = strings.Cut(crate, ".")
	file = cleanPath(file)
	pkg := packageDir(file)
	switch {
	case isRust && isAbs(file):
		// A crate outside the workspace, which cargo compiles from the crate's
		// own directory. The two spellings of that directory differ when a
		// symlink led there, and a comp_dir that is some other directory is not
		// one of them.
		n.root(pkg, crate)
		if path.Base(dir) == path.Base(pkg) {
			n.root(dir, crate)
		}
	case isRust && pkg == ".":
		// The package IS the workspace root, so its path inside the workspace
		// is a bare src/lib.rs, which every other such crate would share.
		n.root(dir, crate)
	case !isAbs(file) && path.Ext(file) != "":
		// A name the build gave relative to its own directory. A unit named
		// absolutely says nothing of the kind about comp_dir: TinyGo compiles
		// its C library from wherever the developer happened to be standing.
		n.root(dir, "")
	}
}

// root records that everything under dir is named by label. A real label beats
// an empty one whichever unit comes first, and the filesystem root is never a
// project: stripping it would leave the whole path with one character gone.
func (n *pathNames) root(dir, label string) {
	if dir == "" || dir == "." || path.Dir(dir) == dir || strings.HasSuffix(dir, ":") {
		return
	}
	if n.roots[dir] == "" {
		n.roots[dir] = label
	}
}

// function records which directory a Go package lives in, from one function
// TinyGo declared. Every subprogram counts, the inlined-away ones included.
func (n *pathNames) function(name, file string) {
	pkg := goPackage(name)
	file = cleanPath(file)
	if pkg == "" || !isAbs(file) {
		return
	}
	dir := path.Dir(file)
	if _, seen := n.packages[dir]; seen {
		return
	}
	n.packages[dir] = withVersion(pkg, dir)
	if root, ok := strings.CutSuffix(dir, "/src/runtime"); ok && pkg == "runtime" {
		n.tinygo = root
	}
}

// of names one source file.
func (n *pathNames) of(file string) string {
	p := cleanPath(file)
	if p == "" {
		return ""
	}
	dir, base := path.Split(p)
	if n.tinygo != "" {
		if rest, ok := strings.CutPrefix(p, n.tinygo+"/"); ok {
			return "tinygo/" + rest
		}
	}
	if pkg, ok := n.packages[path.Clean(dir)]; ok {
		if pkg == "main" {
			// The binary holds one package main and does not say what module it
			// is in, so its files go by name alone.
			return base
		}
		return pkg + "/" + base
	}
	for _, c := range cacheLayouts {
		if m := c.at.FindStringSubmatchIndex(p); m != nil {
			return string(c.at.ExpandString(nil, c.to, p, m))
		}
	}
	// The nearest recorded directory above the file.
	for d := path.Dir(p); ; d = path.Dir(d) {
		if label, ok := n.roots[d]; ok {
			return path.Join(label, strings.TrimPrefix(p, d+"/"))
		}
		if path.Dir(d) == d {
			break
		}
	}
	if isAbs(p) || strings.HasPrefix(p, "../") {
		return ".../" + base
	}
	return p
}

// cacheLayouts are the trees cargo and rustc lay out themselves, where the path
// carries the version. Each is matched down to its hash, because a developer may
// well keep their own work in a directory called git/checkouts.
var cacheLayouts = []struct {
	at *regexp.Regexp
	to string
}{
	// The standard library, as rustc spells it and as an installed rust-src does.
	{regexp.MustCompile(`^/rustc/[^/]+/(.+)$`), "$1"},
	{regexp.MustCompile(`/lib/rustlib/src/rust/(library/.+)$`), "$1"},
	{regexp.MustCompile(`^/rust/deps/([^/]+?)-(\d+\.\d+\.\d[^/]*)/(.+)$`), "$1@$2/$3"},
	{regexp.MustCompile(`/registry/src/[^/]+-[0-9a-f]{16}/([^/]+?)-(\d+\.\d+\.\d[^/]*)/(.+)$`), "$1@$2/$3"},
	{regexp.MustCompile(`/git/checkouts/([^/]+)-[0-9a-f]{16}/([0-9a-f]{7,40})/(.+)$`), "$1@$2/$3"},
}

// goPackage is the import path in a function name as TinyGo writes it:
// "path.Name", "(path.Type).Name" or "(*path.Type).Name", with type arguments in
// brackets and a "$1" or "#wasmexport" on the end. Empty for a function made for
// an unnamed type, which belongs to no package.
func goPackage(name string) string {
	name, _, _ = strings.Cut(name, "[")
	if recv, ok := strings.CutPrefix(name, "("); ok {
		recv, _, _ = strings.Cut(recv, ")")
		name = strings.TrimPrefix(recv, "*")
	}
	// The LAST dot: an identifier has none, and gopkg.in/yaml.v3 has two.
	i := strings.LastIndex(name, ".")
	if i <= 0 || strings.ContainsAny(name[:i], "(){}*:$# ") {
		return ""
	}
	return name[:i]
}

// withVersion puts a module's version into an import path when dir is in the
// module cache, where example.com/Lib/sub at v1.2.3 lives in
// example.com/!lib@v1.2.3/sub. Any directory that does not spell out the import
// path that way returns it unchanged, Go's own toolchain among them.
func withVersion(pkg, dir string) string {
	at := strings.LastIndex(dir, "@")
	if at < 0 {
		return pkg
	}
	version, sub, inSub := strings.Cut(dir[at:], "/")
	mod := pkg
	if inSub {
		var ok bool
		if mod, ok = strings.CutSuffix(pkg, "/"+sub); !ok {
			return pkg
		}
	}
	if !strings.HasSuffix(unescapeModule(dir[:at]), "/"+mod) {
		return pkg
	}
	return path.Join(mod+unescapeModule(version), sub)
}

// unescapeModule undoes the module cache's case folding, "!x" for "X".
func unescapeModule(s string) string {
	parts := strings.Split(s, "!")
	for i := 1; i < len(parts); i++ {
		if p := parts[i]; p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}

// packageDir is the directory of the cargo package a crate root file belongs
// to: what holds its src/, or where it sits when it is not in one.
func packageDir(file string) string {
	dir := path.Dir(file)
	if path.Base(dir) == "src" {
		return path.Dir(dir)
	}
	return dir
}

// cleanPath is the one spelling every comparison above is made in. Windows
// toolchains write backslashes, and mix the two.
func cleanPath(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(slashed(p))
}

func slashed(p string) string { return strings.ReplaceAll(p, `\`, "/") }

// isAbs covers both families, because the machine that built the wasm need not
// be the kind of machine that packages it. "C:x" is not absolute to Windows and
// still names a drive.
func isAbs(p string) bool {
	return strings.HasPrefix(p, "/") || len(p) >= 2 && p[1] == ':'
}
