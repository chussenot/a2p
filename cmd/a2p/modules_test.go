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

// A configuration can offer what is made in an account of AWS, with the module that is called after it.
func TestModuleOfACloud(t *testing.T) {
	c := &server.Config{
		Placements: []capacity.Placement{{Name: "aws-dev-eu", Provider: "aws", Account: "111122223333", Region: "eu-west-1", Residency: "eu", Environment: "development"}},
		Offerings: []capacity.Offering{
			{Kind: "object-storage", Plan: "standard", Module: "terraform-aws", Placements: []string{"aws-dev-eu"}, Description: "Former versions stay for 30 days", Settings: capacity.Parameters{"root_module": 1, "expire_noncurrent_days": 30}},
			{Kind: "access", Module: "terraform-aws", Placements: []string{"aws-dev-eu"}, Settings: capacity.Parameters{"root_module": 1}},
		},
	}
	r, err := modules(c, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"object-storage", "access"} {
		if applied, available, readable := r.Sources(capacity.Way{Module: "terraform-aws", Format: 2, Placement: "aws-dev-eu"}); applied != "gitlab" || available != "gitlab" || !readable || r.For(kind).Describe().Name != "terraform-aws" {
			t.Errorf("%s: %s, %s, %v", kind, applied, available, readable)
		}
	}
	c.Offerings[0].Module = "terraform" // which makes things in the cluster
	if _, err := modules(c, nil, nil); err == nil {
		t.Error("the module of the cluster was taken for a storage")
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
