package main

import (
	"fmt"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/server"
)

// What agents and readers are told of who provides each kind. The registry refuses a program that
// has a kind without a module.
func TestModules(t *testing.T) {
	r, err := modules(&server.Config{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"namespace": "terraform gitlab kubernetes", "gitlab-group": "crossplane argocd crossplane"}
	for _, k := range capacity.Kinds() {
		if k.Declared {
			if r.For(k.Name) != nil {
				t.Errorf("%s is offered without a configuration", k.Name)
			}
			continue
		}
		d := r.For(k.Name).Describe()
		said := want[k.Name]
		if said == "" {
			said = "argocd argocd argocd"
		}
		if got := fmt.Sprint(d.Engine, " ", d.Applied, " ", d.Available); got != said {
			t.Errorf("%s: %s, want %s", k.Name, got, said)
		}
	}
}

// sources are those that the program gives the store.
func sources(w capacity.Way) (applied, available string, readable bool) {
	r, err := modules(&server.Config{}, nil, nil)
	if err != nil {
		panic(err)
	}
	return r.Sources(w)
}

func ways(t *testing.T) capacity.Ways {
	t.Helper()
	r, err := modules(&server.Config{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r.Ways()
}
