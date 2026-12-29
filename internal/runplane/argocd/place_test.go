package argocd

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/runplane/runplanetest"
)

// placed is a kind in format 2, in elsewhere.
func placed(name string) runplanetest.Kind {
	k, settings := kind(name), decidedFor[name]
	k.Format, k.Placement, k.UID, k.Settings = 2, "elsewhere", runplanetest.UID, &settings
	return k
}

// What a file of format 2 has in another way than one of format 1, which others rely on: the chart, the admission policy of the
// platform (platform/a2p/), and an import.
func TestFileOfAPlacement(t *testing.T) {
	const text = `
  "spec": {
    "project": "a2p-elsewhere",
    "source": {
      "repoURL": "https://gitlab.example/platform/charts.git",
      "targetRevision": "v1.2.0",
      "path": "platform/%s",
      "helm": {
        "valuesObject": {
%s
        }
      }
    },
    "destination": {
      "server": "https://kubernetes.default.svc"
    },
`
	for _, tt := range []struct {
		kind   string
		p      capacity.Parameters
		values string
	}{
		{"postgresql", capacity.Parameters{"plan": "tiny"}, `          "uid": "cap-0123456789abcdef0123456789abcdef",
          "name": "x",
          "owner": "alice",
          "plan": "tiny",
          "memoryMiB": 96,
          "storageMiB": 256,
          "maxConnections": 20`},
		{"attachment", attached, `          "uid": "cap-0123456789abcdef0123456789abcdef",
          "serviceUid": "cap-fedcba9876543210fedcba9876543210",
          "name": "x",
          "owner": "alice",
          "serviceKind": "redis",
          "service": "orders",
          "serviceNamespace": "a2p-redis-orders",
          "namespace": "team-a",
          "alias": "cache",
          "rotation": 1`},
	} {
		k := placed(tt.kind)
		if want := "capacity/argocd/elsewhere/" + tt.kind + "/x.json"; k.Path("x") != want {
			t.Errorf("the file is %s, want %s", k.Path("x"), want)
		}
		content, err := k.Render("x", "alice", tt.p)
		if want := fmt.Sprintf(text, tt.kind, tt.values); err != nil || !strings.Contains(string(content), want) {
			t.Errorf("%s: %v\n%s\nwant in it%s", tt.kind, err, content, want)
		}
	}
}

// A file can be of another configuration than that of the server, and not of another form.
func TestFileOfAnotherConfiguration(t *testing.T) {
	k := placed("postgresql")
	content, err := k.Render("x", "alice", capacity.Parameters{"plan": "tiny"})
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		from, to string
		read     bool
	}{
		"other settings":            {`"memoryMiB": 96`, `"memoryMiB": 97`, true},
		"another plan":              {`"plan": "tiny"`, `"plan": "gone"`, true},
		"another revision":          {`"v1.2.0"`, `"v1.3.0"`, true},
		"another project":           {`"a2p-elsewhere"`, `"a2p-other"`, true},
		"another repository":        {`https://gitlab.example/platform`, `https://gitlab.example/other`, true},
		"another id":                {`"cap-0`, `"cap-1`, true},
		"another connection limit":  {`"maxConnections": 20`, `"maxConnections": 21`, true},
		"no id":                     {`"cap-0`, `"0`, false},
		"no memory":                 {`"memoryMiB": 96,`, ``, false},
		"no connections":            {`"maxConnections": 20`, `"maxConnections": 0`, false},
		"no revision":               {`"v1.2.0"`, `""`, false},
		"a credential in the URL":   {`https://gitlab.example`, `https://a:b@gitlab.example`, false},
		"another chart":             {`"platform/postgresql"`, `"platform/redis"`, false},
		"a namespace":               {`"server": "https`, `"namespace": "kube-system", "server": "https`, false},
		"a value that is not known": {`"plan": "tiny"`, `"image": "x", "plan": "tiny"`, false},
	} {
		changed := strings.Replace(string(content), tt.from, tt.to, 1)
		found, err := k.Module.Parse(k.Order("x"), []byte(changed))
		if changed == string(content) || (err == nil) != tt.read {
			t.Errorf("%s: %v", name, err)
		} else if tt.read {
			if again, _ := k.Module.Render(found); string(again) != changed {
				t.Errorf("%s: written again, it is\n%s", name, again)
			}
		}
	}
}

func TestSettingsOfAnOffering(t *testing.T) {
	at := func(name, says string) capacity.Placement {
		p := capacity.Placement{Name: name, Provider: "kubernetes"}
		if says != "" {
			p.Modules = map[string]jsontext.Value{"argocd": jsontext.Value(says)}
		}
		return p
	}
	const charts = `{"project":"a2p-elsewhere","repository":"https://gitlab.example/platform/charts.git","revision":"%s"}`
	good := []capacity.Placement{at("elsewhere", fmt.Sprintf(charts, strings.Repeat("a1", 20)))}
	numbers := func(memory, storage any) capacity.Parameters {
		return capacity.Parameters{"memory_mib": memory, "storage_mib": storage}
	}
	for name, tt := range map[string]struct {
		kind     string
		settings capacity.Parameters
		places   []capacity.Placement
		want     string
	}{
		"right":                {"redis", numbers(64, 256), good, ""},
		"an attachment":        {"attachment", nil, good, ""},
		"none":                 {"redis", nil, good, "the setting memory_mib must be a whole number from 32 to 131072\nthe setting storage_mib must be a whole number from 64 to 1048576"},
		"too much, and a text": {"redis", numbers(200000, "256"), good, "the setting memory_mib must be a whole number from 32 to 131072\nthe setting storage_mib must be a whole number from 64 to 1048576"},
		"no connections":       {"mysql", numbers(64, 256), good, "the setting max_connections must be a whole number from 10 to 1000"},
		"not one of the kind":  {"redis", capacity.Parameters{"memory_mib": 64, "storage_mib": 256, "max_connections": 20}, good, "the module argocd has no setting max_connections for a redis"},
		"none for this module": {"redis", numbers(64, 256), []capacity.Placement{at("bare", "")}, "the member argocd of the placement bare: there is none"},
		"none, in local":       {"redis", numbers(64, 256), []capacity.Placement{at(capacity.Local, "")}, "the member argocd of the placement local: there is none"},
		"a branch or a tag": {"redis", numbers(64, 256), []capacity.Placement{at("a", fmt.Sprintf(charts, "main")), at("b", string(elsewhere))},
			"the member argocd of the placement a: revision must be a commit, with its 40 digits: \"main\"\nthe member argocd of the placement b: revision must be a commit, with its 40 digits: \"v1.2.0\""},
		"a part of a commit": {"redis", numbers(64, 256), []capacity.Placement{at("a", fmt.Sprintf(charts, "a1a1a1a"))},
			"the member argocd of the placement a: revision must be a commit, with its 40 digits: \"a1a1a1a\""},
		"not known": {"redis", numbers(64, 256), []capacity.Placement{at("a", `{"token":"x"}`)}, `the member argocd of the placement a: json: unknown field "token"`},
		"no form": {"redis", numbers(64, 256), []capacity.Placement{at("a", `{"project":"A","repository":"https://a:b@x/y","revision":"-x"}`)},
			"the member argocd of the placement a: project has not the form of one: \"A\"\nthe member argocd of the placement a: repository has not the form of one: \"https://a:b@x/y\"\nthe member argocd of the placement a: revision has not the form of one: \"-x\""},
	} {
		got := ""
		if err := errors.Join(New(nil).CheckOffering(capacity.Offering{Kind: tt.kind, Settings: tt.settings}, tt.places)...); err != nil {
			got = err.Error()
		}
		if got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

// Each placement has a parent of its own, which says what was applied.
func TestParentOfAPlacement(t *testing.T) {
	for name, k := range map[string]runplanetest.Kind{"a2p-redis": kind("redis"), "a2p-placement-elsewhere": placed("redis")} {
		o := &runplanetest.Objects{}
		_, err := New(&runplanetest.GitLab{}).Observe(context.Background(), runplane.Look{
			Order: k.Whole("x", "alice", capacity.Parameters{"plan": "small"}), OnMain: true, Accepted: strings.Repeat("a", 40), Cluster: o, Log: slog.New(slog.DiscardHandler),
		})
		if err != nil || len(o.Asked) == 0 || o.Asked[0] != applicationPath(name) {
			t.Errorf("asked for %v, want %s first: %v", o.Asked, name, err)
		}
	}
}
