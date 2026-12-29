package runplanetest_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
	"github.com/chussenot/a2p/internal/runplane/terraform"
)

// simple is Terraform with its first format alone, whatever format it is asked for.
type simple struct{ runplane.Module }

func (m simple) Describe() runplane.Description {
	d := m.Module.Describe()
	d.Format, d.Providers = 1, nil
	return d
}

func (m simple) File(o runplane.Order) string {
	o.Format = 1
	return m.Module.File(o)
}

func (m simple) Render(o runplane.Order) ([]byte, error) {
	o.Format = 1
	return m.Module.Render(o)
}

func (m simple) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	format := at.Format
	at.Format = 1
	found, err := m.Module.Parse(at, content)
	if err == nil {
		found.Format = format
	}
	return found, err
}

func (m simple) Observe(ctx context.Context, l runplane.Look) (runplane.Evidence, error) {
	l.Format = 1
	return m.Module.Observe(ctx, l)
}

// altered is a module that passes, with one method that a test replaced.
type altered struct {
	runplane.Module
	describe   func(runplane.Description) runplane.Description
	file       func(runplane.Order) string
	render     func(runplane.Order, []byte) []byte
	parse      func(runplane.Order, []byte) (runplane.Order, error)
	connection *runplane.Connection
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

func (m altered) Connection(runplane.Order) *runplane.Connection { return m.connection }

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

// moreFormats is Terraform with formats 2 and 3, whose files have a member more, which says the id and the
// format, and a directory for each placement: one for both formats, or one for each.
type moreFormats struct {
	runplane.Module
	directories [2]string
	reads       func(at runplane.Order, content []byte) int // which format a file is
}

func (m moreFormats) Describe() runplane.Description {
	d := m.Module.Describe()
	d.Format, d.Providers = 3, map[string][]string{"namespace": {"kubernetes"}}
	return d
}

func (m moreFormats) File(o runplane.Order) string {
	if o.Format == 1 {
		return m.Module.File(o)
	}
	return m.directories[o.Format-2] + "/" + o.Placement.Name + "/" + o.Name + ".json"
}

func (m moreFormats) Render(o runplane.Order) ([]byte, error) {
	content, err := m.Module.Render(o)
	if o.Format > 1 {
		content = []byte(strings.Replace(string(content), "{", fmt.Sprintf(`{"chart":"%d %s %s",`, o.Format, o.UID, o.ResourceName()), 1))
	}
	return content, err
}

func (m moreFormats) Parse(at runplane.Order, content []byte) (runplane.Order, error) {
	at.Format = m.reads(at, content)
	if at.Format == 1 {
		return m.Module.Parse(at, content)
	}
	if said := strings.Fields(string(chart.Find(content))); len(said) > 1 {
		at.UID = said[1]
	}
	found, err := m.Module.Parse(at, chart.ReplaceAll(content, []byte("{")))
	if want, _ := m.Render(found); err != nil || !runplanetest.SameJSON(want, content) || at.UID == "" {
		return runplane.Order{}, errors.New("not the file of this Capacity")
	}
	return found, nil
}

// A module with several formats passes when it knows them apart, by their places or by their contents.
func TestFormats(t *testing.T) {
	byPlace := func(at runplane.Order, _ []byte) int { return at.Format }
	byContent := func(_ runplane.Order, content []byte) int {
		switch said := string(chart.Find(content)); {
		case strings.Contains(said, `"3 `):
			return 3
		case said != "":
			return 2
		}
		return 1
	}
	byBoth := func(at runplane.Order, content []byte) int {
		if at.Format == 1 {
			return 1
		}
		return max(2, byContent(at, content))
	}
	one, two := [2]string{"capacity/x", "capacity/x"}, [2]string{"capacity/x", "capacity/y"}
	for name, tt := range map[string]struct {
		directories [2]string
		reads       func(runplane.Order, []byte) int
		want        string
	}{
		"two places":                       {two, byPlace, ""},
		"one place":                        {one, byBoth, ""},
		"one place, content not looked at": {one, byPlace, "its file, where format 3 has its own, is read as format 0"},
		"two places, place not looked at":  {two, byContent, "its file, where format 1 has its own, is read as format 2, <nil> (format 2)"},
		"always the first":                 {two, func(runplane.Order, []byte) int { return 1 }, "(format 2)"},
	} {
		faults := strings.Join(runplanetest.Faults(func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module {
			return moreFormats{simple{terraform.New(g, o)}, tt.directories, tt.reads}
		}, nil), "\n")
		if tt.want == "" && faults != "" || !strings.Contains(faults, tt.want) {
			t.Errorf("%s: %q, want %q", name, faults, tt.want)
		}
	}
}

// oneDirectory is a module that forgets the placement.
type oneDirectory struct{ moreFormats }

func (m oneDirectory) File(o runplane.Order) string {
	o.Placement.Name = "x"
	return m.moreFormats.File(o)
}

func TestPlacementForgotten(t *testing.T) {
	faults := runplanetest.Faults(func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module {
		return oneDirectory{moreFormats{simple{terraform.New(g, o)}, [2]string{"a", "b"}, func(at runplane.Order, _ []byte) int { return at.Format }}}
	}, nil)
	if want := "two placements have the path a/x/x.json"; !strings.Contains(strings.Join(faults, "\n"), want) {
		t.Errorf("no fault %q in %q", want, faults)
	}
}

// Each rule of the conformance test, broken once: a test that finds nothing proves nothing.
func TestARuleBroken(t *testing.T) {
	if faults := runplanetest.Faults(func(g *runplanetest.GitLab, o *runplanetest.Objects) runplane.Module {
		return altered{Module: simple{terraform.New(g, o)}}
	}, nil); faults != nil {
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
		"from the kind, the name, the format and the placement alone": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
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
		"a file of the first format says more than it did": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.render = func(o runplane.Order, content []byte) []byte {
				return []byte(strings.Replace(string(content), "{", `{"uid":"`+o.UID+`",`, 1))
			}
		},
		"has a field for a credential": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.connection = &runplane.Connection{Attributes: map[string]any{"password": "x"}}
		},
		"its connection is not what the table of kinds says of it": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.connection = &runplane.Connection{Interface: "redis", Attributes: map[string]any{"host": "x"}}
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
		"the evidence is of": func(m *altered, _ *runplanetest.GitLab, _ *runplanetest.Objects) {
			m.observe = func(_ context.Context, _ runplane.Look, e runplane.Evidence, err error) (runplane.Evidence, error) {
				e.At = time.Now().Add(time.Hour)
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
			m := altered{Module: simple{terraform.New(g, o)}}
			breaks(&m, g, o)
			return m
		}, nil)
		if !strings.Contains(strings.Join(faults, "\n"), want) {
			t.Errorf("no fault %q in %q", want, faults)
		}
	}
}
