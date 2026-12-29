package runplanetest_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

// altered is a module that passes, with one method that a test replaced.
type altered struct {
	runplane.Module
	describe   func(runplane.Description) runplane.Description
	file       func(runplane.Order) string
	render     func(runplane.Order, []byte) []byte
	parse      func(runplane.Order, []byte) (runplane.Order, error)
	connection any
	observe    func(context.Context, runplane.Look, runplane.Evidence, error) (runplane.Evidence, error)
}

func (m altered) Describe() runplane.Description {
	d := m.Module.Describe()
	if m.describe != nil {
		d = m.describe(d)
	}
	return d
}

func (m altered) File(o runplane.Order) string {
	if m.file != nil {
		return m.file(o)
	}
	return m.Module.File(o)
}

func (m altered) Render(o runplane.Order) ([]byte, error) {
	content, err := m.Module.Render(o)
	if m.render != nil {
		content = m.render(o, content)
	}
	return content, err
}

func (m altered) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	if m.parse != nil {
		return m.parse(at, content)
	}
	return m.Module.Parse(at, content)
}

func (m altered) Connection(runplane.Order) any { return m.connection }

func (m altered) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	e, err := m.Module.Observe(ctx, l)
	if m.observe != nil {
		return m.observe(ctx, l, e, err)
	}
	return e, err
}

// chart is a member that a module adds to each file, and does not compare.
var chart = regexp.MustCompile(`\{\s*"chart":\s*"[^"]*",`)

func withChart(o runplane.Order, content []byte) []byte {
	return []byte(strings.Replace(string(content), "{", `{"chart":"`+o.ResourceName()+`",`, 1))
}

// goneWhen takes what cannot be read for gone.
func goneWhen(so bool, e runplane.Evidence) runplane.Evidence {
	for i := range e.Resources {
		if so {
			e.Resources[i].State = capacity.Absent
		}
	}
	return e
}

// twoFormats is Terraform with a format 2, whose files have a member more and a directory of their own,
// or the one of format 1.
type twoFormats struct {
	runplane.Module
	directory string
	reads     func(at runplane.Order, content []byte) int // which format a file is
}

func (m twoFormats) Describe() runplane.Description {
	d := m.Module.Describe()
	d.Format = 2
	return d
}

func (m twoFormats) File(o runplane.Order) string {
	if o.Format == 2 {
		return m.directory + "/" + o.Name + ".json"
	}
	return m.Module.File(o)
}

func (m twoFormats) Render(o runplane.Order) ([]byte, error) {
	content, err := m.Module.Render(o)
	if o.Format == 2 {
		content = withChart(o, content)
	}
	return content, err
}

func (m twoFormats) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	at.Format = m.reads(at, content)
	if at.Format == 2 {
		if string(content) != string(withChart(at, chart.ReplaceAll(content, []byte("{")))) {
			return runplane.Order{}, errors.New("not the chart of this Capacity")
		}
		content = chart.ReplaceAll(content, []byte("{"))
	}
	return m.Module.Parse(at, content)
}

// A module with two formats passes when it knows them apart, by their places or by their contents.
func TestTwoFormats(t *testing.T) {
	byPlace := func(at runplane.Order, _ []byte) int { return at.Format }
	byContent := func(_ runplane.Order, content []byte) int {
		if chart.Match(content) {
			return 2
		}
		return 1
	}
	const former = "terraform/platform/capacity"
	for name, tt := range map[string]struct {
		directory string
		reads     func(runplane.Order, []byte) int
		want      string
	}{
		"two places":                       {"capacity/terraform", byPlace, ""},
		"one place":                        {former, byContent, ""},
		"one place, content not looked at": {former, byPlace, "its file, where format 2 has its own, is read as format 0"},
		"two places, place not looked at":  {"capacity/terraform", byContent, "its file, where format 1 has its own, is read as format 2, <nil> (format 2)"},
		"always the first":                 {former, func(runplane.Order, []byte) int { return 1 }, "(format 2)"},
	} {
		faults := strings.Join(runplanetest.Faults(func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module {
			return twoFormats{terraform.New(g, o), tt.directory, tt.reads}
		}), "\n")
		if tt.want == "" && faults != "" || !strings.Contains(faults, tt.want) {
			t.Errorf("%s: %q, want %q", name, faults, tt.want)
		}
	}
}

// Each rule of the conformance test, broken once: a test that finds nothing proves nothing.
func TestARuleBroken(t *testing.T) {
	if faults := runplanetest.Faults(func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module {
		return altered{Module: terraform.New(g, o)}
	}); faults != nil {
		t.Fatalf("a module that passes: %v", faults)
	}
	count := 0
	for want, breaks := range map[string]func(*altered, *runplanetest.GitLab, *runplanetest.Objects){
		"the description lacks something": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.describe = func(d runplane.Description) runplane.Description { d.Available = ""; return d }
		},
		"names nosuchkind, which is no kind": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.describe = func(d runplane.Description) runplane.Description { d.Kinds = append(d.Kinds, "nosuchkind"); return d }
		},
		"from the kind, the name and the format alone": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.file = func(o runplane.Order) string { return "platform/" + o.Owner + "/" + o.Name + ".json" }
		},
		"the path platform/x.json is not": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.file = func(o runplane.Order) string { return "platform/" + o.Name[:min(len(o.Name), 39)] + ".json" }
		},
		"two files of": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.render = func(_ runplane.Order, content []byte) []byte {
				count++
				return []byte(strings.Replace(string(content), "{", fmt.Sprintf(`{"made":%d,`, count), 1))
			}
		},
		"is read as": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.parse = func(at runplane.Order, _ []byte) (runplane.Order, error) { return at, nil }
		},
		"a file with a field added to $.parameters was read": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.parse = func(at runplane.Order, _ []byte) (runplane.Order, error) { return at, nil }
		},
		"a file with another $.chart was read as if nothing had changed": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.render = withChart
			m.parse = func(at runplane.Order, content []byte) (runplane.Order, error) {
				return m.Module.Parse(at, chart.ReplaceAll(content, []byte("{")))
			}
		},
		"a file with an empty object was refused, and read as": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.parse = func(at runplane.Order, content []byte) (runplane.Order, error) {
				found, err := m.Module.Parse(at, content)
				if err != nil {
					found.Owner = runplanetest.Owner
				}
				return found, err
			}
		},
		"the file of x was read as that of y": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.render = withChart
			m.parse = func(at runplane.Order, content []byte) (runplane.Order, error) {
				return m.Module.Parse(at, chart.ReplaceAll(content, []byte("{")))
			}
		},
		"has a field for a credential": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.connection = map[string]string{"password": "x"}
		},
		"with a file that cannot be read: panic": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, l runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				_ = l.Parameters["pods"].(int)
				return e, err
			}
		},
		"with a cluster that is silent, on main true: 2 calls": func(m *altered, _ *runplanetest.GitLab, o *runplanetest.Objects) {
			m.observe = func(ctx context.Context, _ runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				_, _ = o.Get(ctx, "/again", nil)
				return e, err
			}
		},
		"with a cluster that is silent it has no resource": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, _ runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				e.Resources = nil
				return e, err
			}
		},
		"refused by the cluster, on main true": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, l runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				return goneWhen(l.OnMain, e), err
			}
		},
		"refused by the cluster, on main false": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, l runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				return goneWhen(!l.OnMain, e), err
			}
		},
		"with a GitLab that is silent, on main true": func(m *altered, g *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(ctx context.Context, _ runplane.Look, e runplane.Evidence, _ error) (runplane.Evidence, error) {
				_, _ = g.Contains(ctx, "", "")
				return e, nil
			}
		},
		"with a GitLab that is silent, on main false": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, l runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				if err != nil && !l.OnMain { // what GitLab did not say is taken for done
					return goneWhen(true, runplane.Evidence{Execution: capacity.Executed, Resources: []capacity.Resource{{}}}), nil
				}
				return e, err
			}
		},
		"after a release Namespace a2p-ns-x is different": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, l runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				if !l.OnMain && err == nil && e.Resources[0].State == capacity.Absent {
					e.Resources[0].State = capacity.Different
				}
				return e, err
			}
		},
		"the evidence repeats a credential": func(m *altered, _ *runplanetest.GitLab, o *runplanetest.Objects) {
			m.observe = func(_ context.Context, _ runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				e.Message = o.Answer
				return e, err
			}
		},
		"the evidence repeats a credential: {Execution:executed": func(m *altered, _ *runplanetest.GitLab, o *runplanetest.Objects) {
			m.observe = func(_ context.Context, _ runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				if e.Run != nil {
					e.Run.URL += o.Answer
				}
				return e, err
			}
		},
		"the execution executed has the run <nil>": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, _ runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				e.Run = nil
				return e, err
			}
		},
		"the execution executed has the run &{ID:1 URL: Revision: ": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, _ runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				if e.Run != nil {
					e.Run.Revision = ""
				}
				return e, err
			}
		},
		"a Secret was read": func(m *altered, _ *runplanetest.GitLab, o *runplanetest.Objects) {
			m.observe = func(ctx context.Context, _ runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				_, _ = o.Get(ctx, "/api/v1/namespaces/a2p-ns-x/secrets/x", &struct{}{})
				return e, err
			}
		},
	} {
		faults := runplanetest.Faults(func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module {
			m := altered{Module: terraform.New(g, o)}
			breaks(&m, g, o)
			return m
		})
		if !strings.Contains(strings.Join(faults, "\n"), want) {
			t.Errorf("no fault %q in %q", want, faults)
		}
	}
}
