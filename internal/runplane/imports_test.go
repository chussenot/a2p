package runplane_test

import (
	"errors"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const a2p = "github.com/chussenot/a2p/internal/"

// The direction of the packages (openspec, run-plane): the domain knows nobody, the control plane
// knows no module, and a module has no way out but the interfaces it was given. Only what a package
// states counts: a module reaches net/http through the package of the types it reads.
func TestDirectionOfTheImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var modules []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != "runplanetest" && e.Name() != "testdata" {
			modules = append(modules, "runplane/"+e.Name())
		}
	}
	if !slices.Contains(modules, "runplane/terraform") {
		t.Fatalf("the modules are %v", modules)
	}
	own := func(pkg string, allowed ...string) {
		for _, path := range imports(t, pkg) {
			if name, ours := strings.CutPrefix(path, a2p); ours && !slices.Contains(allowed, name) {
				t.Errorf("%s imports %s", pkg, name)
			}
		}
	}
	own("capacity")
	own("ucp")
	own("runplane", "capacity", "upstream")
	for _, pkg := range []string{"server", "store"} {
		for _, path := range imports(t, pkg) {
			if strings.HasPrefix(path, a2p+"runplane/") {
				t.Errorf("%s imports the module %s", pkg, path)
			}
		}
	}
	for _, module := range modules {
		// A module may build on another one: Argo CD applies the files of Crossplane.
		own(module, append([]string{"capacity", "gitlab", "runplane", "upstream"}, modules...)...)
		for _, path := range imports(t, module) {
			if !strings.HasPrefix(path, a2p) && !slices.Contains(harmless, path) {
				t.Errorf("%s imports %s: a module has no way out of its own, no clock and no chance, and needs no dependency", module, path)
			}
		}
		files, _ := filepath.Glob(filepath.Join("..", module, "*.go"))
		conforms := false
		for _, file := range files {
			if parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0); err != nil {
				t.Fatal(err)
			} else if strings.HasSuffix(file, "_test.go") {
				conforms = conforms || callsConformance(parsed)
			} else {
				for _, fault := range beyond(parsed) {
					t.Errorf("%s %s", file, fault)
				}
			}
		}
		if !conforms {
			t.Errorf("no test of %s calls runplanetest.Run", module)
		}
	}
	// Else a module could be somewhere that the lines above do not look.
	for _, path := range imports(t, "../cmd/a2p") {
		name, ours := strings.CutPrefix(path, a2p)
		if ours && !slices.Contains(append([]string{"capacity", "gitlab", "kube", "runplane", "server", "store", "ucp"}, modules...), name) {
			t.Errorf("cmd/a2p imports %s: a module is in internal/runplane", name)
		}
	}
}

// a2p has no identity in a cloud (openspec, agent-access), so no use for a library of one: its programs need no module but
// those of the database.
func TestNoLibraryOfACloud(t *testing.T) {
	packages := 0
	for _, root := range []string{"..", "../../cmd"} {
		if err := filepath.WalkDir(root, func(dir string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return err
			}
			p, err := build.ImportDir(dir, 0)
			if _, none := errors.AsType[*build.NoGoError](err); none {
				return nil
			}
			packages++
			for _, path := range p.Imports {
				first, _, _ := strings.Cut(path, "/")
				if known := []string{a2p, "github.com/jackc/pgx/v5", "github.com/prometheus/client_golang/"}; strings.Contains(first, ".") &&
					!slices.ContainsFunc(known, func(prefix string) bool { return strings.HasPrefix(path, prefix) }) {
					t.Errorf("%s imports %s", dir, path)
				}
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if packages < 10 {
		t.Errorf("only %d packages were looked at", packages)
	}
}

// harmless are the packages of Go that a module may import: they reach nothing, and say the same at
// any time.
var harmless = []string{"cmp", "context", "encoding/json", "errors", "fmt", "maps", "math/big", "path", "reflect", "regexp", "slices", "strconv", "strings", "time"}

func imports(t *testing.T, pkg string) []string {
	t.Helper()
	p, err := build.ImportDir(filepath.Join("..", pkg), 0)
	if err != nil {
		t.Fatal(err)
	}
	return p.Imports
}

// beyond says what a file of a module does besides reading through the interfaces it was given: it uses
// a client, or it looks for one behind such an interface.
func beyond(file *ast.File) (faults []string) {
	clients := map[string]bool{} // by the name that the file has for them
	for _, i := range file.Imports {
		path, _ := strconv.Unquote(i.Path.Value)
		name, ours := strings.CutPrefix(path, a2p)
		if ours && i.Name != nil {
			faults = append(faults, "calls "+name+" "+i.Name.Name)
		}
		clients[path[strings.LastIndex(path, "/")+1:]] = name == "gitlab" || name == "upstream"
	}
	values := []string{"string", "int", "bool"}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			from, _ := n.X.(*ast.Ident)
			if from != nil && (clients[from.Name] && !strings.HasPrefix(n.Sel.Name, "Err") && n.Sel.Name != "Pipeline" && n.Sel.Name != "Job" ||
				from.Name == "reflect" && n.Sel.Name != "DeepEqual" || from.Name == "time" && n.Sel.Name != "Time" && n.Sel.Name != "RFC3339") {
				faults = append(faults, "uses "+from.Name+"."+n.Sel.Name)
			}
		case *ast.TypeAssertExpr:
			if to, ok := n.Type.(*ast.Ident); !ok || !slices.Contains(values, to.Name) {
				faults = append(faults, "asserts a type that is no plain value")
			}
		}
		return true
	})
	return faults
}

// callsConformance looks for the conformance test in a test of the file.
func callsConformance(file *ast.File) (calls bool) {
	for _, d := range file.Decls {
		test, ok := d.(*ast.FuncDecl)
		if !ok || !strings.HasPrefix(test.Name.Name, "Test") {
			continue
		}
		ast.Inspect(test, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if f, ok := call.Fun.(*ast.SelectorExpr); ok {
					from, _ := f.X.(*ast.Ident)
					calls = calls || from != nil && from.Name == "runplanetest" && f.Sel.Name == "Run"
				}
			}
			return true
		})
	}
	return calls
}

// Each way around the rules, once.
func TestAWayAround(t *testing.T) {
	parse := func(body string) *ast.File {
		file, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x\n"+body, 0)
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	for body, want := range map[string]string{
		`import gl "github.com/chussenot/a2p/internal/gitlab"`:                               "calls gitlab gl",
		`import . "github.com/chussenot/a2p/internal/gitlab"`:                                "calls gitlab .",
		"import \"github.com/chussenot/a2p/internal/gitlab\"\nvar p = gitlab.New":            "uses gitlab.New",
		"import \"github.com/chussenot/a2p/internal/upstream\"\nvar c = upstream.HTTPClient": "uses upstream.HTTPClient",
		`var w = m.(interface{ CreateCommit() })`:                                            "asserts a type that is no plain value",
		`var w = reflect.ValueOf(m).MethodByName("CreateCommit")`:                            "uses reflect.ValueOf",
		"import \"time\"\nvar now = time.Now()":                                              "uses time.Now",
		"import \"time\"\nvar at = time.Time{}.Format(time.RFC3339)":                         "",
		`var w = m.(writer)`:              "asserts a type that is no plain value",
		`func f() { switch m.(type) {} }`: "asserts a type that is no plain value",
		"import \"github.com/chussenot/a2p/internal/gitlab\"\nvar e, p, s = gitlab.ErrUnknownCommit, gitlab.Pipeline{}, v.(string)\nvar j gitlab.Job": "",
	} {
		if got := strings.Join(beyond(parse(body)), "\n"); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
	for body, want := range map[string]bool{
		`func TestModule(t *testing.T) { runplanetest.Run(t, build) }`: true,
		`var _ = runplanetest.Run`:                                     false,
		`func TestModule(t *testing.T) { _ = runplanetest.Run }`:       false,
		`func helper(t *testing.T) { runplanetest.Run(t, build) }`:     false,
	} {
		if callsConformance(parse(body)) != want {
			t.Errorf("%s: counts as the conformance test: %v", body, !want)
		}
	}
}
