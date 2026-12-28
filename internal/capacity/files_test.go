package capacity

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// owner is as long as the id of an agent, which is what the files have as the owner.
const owner = "agt-0123456789abcdef0123456789abcdef"

// examples has two Capacities of each kind, with the least and with the greatest it can ask for,
// and for an attachment two for each kind of service.
func examples() map[string][]Parameters {
	all := map[string][]Parameters{}
	for _, k := range Kinds() {
		if k == Attachment {
			continue
		}
		least, greatest := Parameters{}, Parameters{}
		for _, d := range k.Parameters {
			switch {
			case d.Type == "integer":
				least[d.Name], greatest[d.Name] = d.Minimum, d.Maximum
			case len(d.Values) > 0:
				least[d.Name], greatest[d.Name] = d.Values[0], d.Values[len(d.Values)-1]
			default:
				least[d.Name], greatest[d.Name] = strings.Repeat("é", d.Minimum), strings.Repeat("a (b), c.d'e_f-", d.Maximum)[:d.Maximum]
			}
		}
		all[k.Name] = []Parameters{least, greatest}
		if k.Attachable {
			all["attachment"] = append(all["attachment"],
				Parameters{"service": k.Name + ".s", "namespace": "n", "alias": "a", "rotation": 1},
				Parameters{"service": k.Name + "." + strings.Repeat("s", 40), "namespace": strings.Repeat("n", 40), "alias": strings.Repeat("a", 20), "rotation": 1000000})
		}
	}
	return all
}

// The tree testdata/files is that of main: a file is where a2p writes it. connections.json has
// where each Capacity is used from. Both were written before the engines had packages of their
// own, and no change may make them different: such a file is on somebody's main. A new kind adds
// its files.
func TestFilesOnMain(t *testing.T) {
	seen, connections := map[string]bool{}, map[string]any{}
	for kind, parameters := range examples() {
		k := Lookup(kind)
		for i, p := range parameters {
			name := fmt.Sprintf("x%d", i)
			path := filepath.Join("testdata", "files", filepath.FromSlash(k.Path(name)))
			seen[path], connections[ID(kind, name)] = true, k.Connection(name, p)
			got, err := k.Render(name, owner, p)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(path)
			if err != nil || string(want) != string(got) {
				t.Errorf("%s (%v) is now:\n%s", path, err, got)
				continue
			}
			gotOwner, back, err := k.Parse(name, want)
			if err != nil || gotOwner != owner || !reflect.DeepEqual(back, p) {
				t.Errorf("%s is read as %s %v, %v", path, gotOwner, back, err)
			}
		}
	}
	got, _ := json.MarshalIndent(connections, "", "  ")
	path := filepath.Join("testdata", "files", "connections.json")
	if want, err := os.ReadFile(path); err != nil || string(want) != string(got)+"\n" {
		t.Errorf("%s (%v) is now:\n%s", path, err, got)
	}
	seen[path] = true
	if err := filepath.WalkDir(filepath.Join("testdata", "files"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !seen[path] {
			t.Errorf("%s belongs to no example", path)
		}
		return err
	}); err != nil {
		t.Error(err)
	}
	if kinds := slices.Sorted(maps.Keys(examples())); len(kinds) != len(Kinds()) {
		t.Errorf("only %v have examples", kinds)
	}
}
