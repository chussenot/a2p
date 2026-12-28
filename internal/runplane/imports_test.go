package runplane_test

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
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
			switch root, _, _ := strings.Cut(path, "/"); {
			case strings.Contains(root, ".") && !strings.HasPrefix(path, a2p):
				t.Errorf("%s imports %s: a module needs no dependency", module, path)
			case root == "net" && path != "net/url", root == "os", root == "syscall", root == "database", root == "plugin", root == "unsafe":
				t.Errorf("%s imports %s: a module has no way out of its own", module, path)
			}
		}
		usesTypesOnly(t, module)
	}
}

func imports(t *testing.T, pkg string) []string {
	t.Helper()
	p, err := build.ImportDir(filepath.Join("..", pkg), 0)
	if err != nil {
		t.Fatal(err)
	}
	return p.Imports
}

// usesTypesOnly reads what a module takes from the packages of the clients: what an answer is made
// of, never a client. It also finds a module whose tests lack the conformance test.
func usesTypesOnly(t *testing.T, module string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join("..", module, "*.go"))
	conforms := false
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			s, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			from, _ := s.X.(*ast.Ident)
			if from == nil {
				return true
			}
			used := from.Name + "." + s.Sel.Name
			conforms = conforms || used == "runplanetest.Run"
			client := from.Name == "gitlab" || from.Name == "upstream"
			if client && !strings.HasPrefix(s.Sel.Name, "Err") && used != "gitlab.Pipeline" && !strings.HasSuffix(file, "_test.go") {
				t.Errorf("%s uses %s: a module reads through the interfaces it was given", file, used)
			}
			return true
		})
	}
	if !conforms {
		t.Errorf("the tests of %s do not call runplanetest.Run", module)
	}
}
