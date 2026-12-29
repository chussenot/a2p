package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
)

// world is a Kubernetes API with three types, and the store of the states. Terraform and its provider are real.
type world struct {
	*httptest.Server
	mu      sync.Mutex
	objects map[string]object // by API path
	states  map[string][]byte // by uid
	locks   map[string][]byte
	writes  []string
	lag     int // how many more lists have a namespace that was removed
	ghost   object
	// before is asked with each call, and says with a status that it is refused.
	before func(call string) int
}

var types = map[string]string{"namespaces": "Namespace", "resourcequotas": "ResourceQuota", "limitranges": "LimitRange", "secrets": "Secret"}

func newWorld(t *testing.T) *world {
	w := &world{objects: map[string]object{}, states: map[string][]byte{}, locks: map[string][]byte{}}
	w.Server = httptest.NewServer(w)
	t.Cleanup(w.Close)
	return w
}

// when sets what happens before each call.
func (w *world) when(before func(call string) int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.before = before
}

func (w *world) get(path string) object {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.objects["/api/v1/namespaces/"+path]
}

func (w *world) wrote(prefix string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, call := range w.writes {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

func (w *world) ServeHTTP(answer http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	call := r.Method + " " + r.URL.Path
	w.mu.Lock()
	before := w.before
	w.mu.Unlock()
	if before != nil {
		if status := before(call); status != 0 {
			say(answer, status, object{"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": status, "reason": "Forbidden", "message": "refused by the test"})
			return
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if r.Method != http.MethodGet {
		w.writes = append(w.writes, call)
	}
	if uid, ok := strings.CutPrefix(r.URL.Path, "/state/"); ok {
		w.state(answer, r.Method, uid, body)
		return
	}
	w.api(answer, r, body)
}

func say(answer http.ResponseWriter, status int, body any) {
	answer.Header().Set("Content-Type", "application/json")
	answer.WriteHeader(status)
	_ = json.NewEncoder(answer).Encode(body)
}

// state is the backend http.
func (w *world) state(answer http.ResponseWriter, method, uid string, body []byte) {
	switch method {
	case http.MethodGet:
		if w.states[uid] == nil {
			answer.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = answer.Write(w.states[uid])
	case http.MethodPost:
		w.states[uid] = body
	case "LOCK":
		if held := w.locks[uid]; held != nil {
			answer.WriteHeader(http.StatusLocked)
			_, _ = answer.Write(held)
			return
		}
		w.locks[uid] = body
	case "UNLOCK":
		delete(w.locks, uid)
	}
}

func (w *world) api(answer http.ResponseWriter, r *http.Request, body []byte) {
	list := func(kind string, items any) object {
		return object{"kind": kind, "apiVersion": "v1", "metadata": object{}, "items": items}
	}
	switch r.URL.Path {
	case "/api":
		say(answer, 200, object{"kind": "APIVersions", "versions": []string{"v1"}})
		return
	case "/apis":
		version := object{"groupVersion": "apiextensions.k8s.io/v1", "version": "v1"}
		say(answer, 200, object{"kind": "APIGroupList", "apiVersion": "v1", "groups": []object{{"name": "apiextensions.k8s.io", "versions": []object{version}, "preferredVersion": version}}})
		return
	case "/apis/apiextensions.k8s.io/v1":
		say(answer, 200, object{"kind": "APIResourceList", "groupVersion": "apiextensions.k8s.io/v1", "resources": []object{
			{"name": "customresourcedefinitions", "kind": "CustomResourceDefinition", "namespaced": false, "verbs": []string{"list"}}}})
		return
	case "/apis/apiextensions.k8s.io/v1/customresourcedefinitions":
		say(answer, 200, object{"kind": "CustomResourceDefinitionList", "apiVersion": "apiextensions.k8s.io/v1", "metadata": object{}, "items": []object{}})
		return
	case "/api/v1":
		var all []object
		for name, kind := range types {
			all = append(all, object{"name": name, "kind": kind, "namespaced": name != "namespaces", "verbs": []string{"get", "list"}})
		}
		say(answer, 200, object{"kind": "APIResourceList", "groupVersion": "v1", "resources": all})
		return
	case "/openapi/v2":
		say(answer, 200, schemas())
		return
	}
	parent, name := path.Split(r.URL.Path)
	switch collection := types[path.Base(r.URL.Path)]; {
	case collection != "" && r.Method == http.MethodGet:
		wanted := strings.TrimPrefix(r.URL.Query().Get("fieldSelector"), "metadata.name=")
		items := []object{}
		if one := w.objects[r.URL.Path+"/"+wanted]; one != nil {
			items = append(items, one)
		} else if w.lag > 0 && w.ghost != nil && collection == "Namespace" {
			items = append(items, w.ghost)
			w.lag--
		}
		say(answer, 200, list(collection+"List", items))
	case collection != "" && r.Method == http.MethodPost:
		made := sent(collection, body)
		if data, is := made["data"].(object); is {
			for name, value := range data {
				data[name] = base64.StdEncoding.EncodeToString([]byte(value.(string)))
			}
		}
		at := r.URL.Path + "/" + made["metadata"].(object)["name"].(string)
		if w.objects[at] != nil {
			say(answer, 409, object{"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": 409, "reason": "AlreadyExists", "message": "already exists"})
			return
		}
		made["kind"], made["apiVersion"] = collection, "v1"
		w.objects[at] = settled(made)
		say(answer, 201, made)
	case types[path.Base(parent)] != "" && w.objects[r.URL.Path] != nil:
		one := w.objects[r.URL.Path]
		switch r.Method {
		case http.MethodPatch:
			var operations []struct {
				Op, Path string
				Value    any
			}
			if err := json.Unmarshal(body, &operations); err != nil {
				panic(fmt.Sprintf("a patch that the test does not know: %s", body))
			}
			for _, o := range operations {
				set(one, strings.Split(strings.TrimPrefix(o.Path, "/"), "/"), o.Value, o.Op == "remove")
			}
			settled(one)
		case http.MethodDelete:
			if one["kind"] == "Namespace" {
				w.ghost = one
			}
			maps.DeleteFunc(w.objects, func(at string, _ object) bool { return at == r.URL.Path || strings.HasPrefix(at, r.URL.Path+"/") })
		}
		say(answer, 200, one)
	default:
		say(answer, 404, object{"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": 404, "reason": "NotFound", "message": name + " not found"})
	}
}

// settled does what the controller of quotas does.
func settled(o object) object {
	if o["kind"] == "ResourceQuota" {
		o["status"] = object{"hard": o["spec"].(object)["hard"]}
	}
	return o
}

func set(o object, path []string, value any, remove bool) {
	name := strings.NewReplacer("~1", "/", "~0", "~").Replace(path[0])
	switch {
	case len(path) > 1:
		if o[name] == nil {
			o[name] = object{}
		}
		set(o[name].(object), path[1:], value, remove)
	case remove:
		delete(o, name)
	default:
		o[name] = value
	}
}

func schemas() object {
	const meta = "io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta"
	text := object{"type": "string"}
	definitions := object{meta: object{"type": "object", "properties": object{
		"name": text, "namespace": text, "annotations": object{"type": "object", "additionalProperties": text}}}}
	for _, kind := range slices.Collect(maps.Values(types)) {
		definitions["io.k8s.api.core.v1."+kind] = object{"type": "object", "properties": object{
			"apiVersion": text, "kind": text, "metadata": object{"$ref": "#/definitions/" + meta}},
			"x-kubernetes-group-version-kind": []object{{"group": "", "kind": kind, "version": "v1"}}}
	}
	return object{"swagger": "2.0", "info": object{"title": "test", "version": "1"}, "paths": object{}, "definitions": definitions}
}

// message says by its number what each field of a message in Protocol Buffers is. The provider writes objects
// in this form, by the numbers in generated.proto of k8s.io/api.
type message map[uint64]field

type field struct {
	name string
	of   message // nil for text
	many byte    // 'm' for a map, 'l' for a list
}

var (
	quantity = message{1: {name: "string"}}
	metadata = message{1: {name: "name"}, 3: {name: "namespace"}, 11: {name: "labels", many: 'm'}, 12: {name: "annotations", many: 'm'}}
	limit    = message{1: {name: "type"}, 4: {name: "default", of: quantity, many: 'm'}, 5: {name: "defaultRequest", of: quantity, many: 'm'}}
	specs    = map[string]message{
		"Namespace":     {},
		"ResourceQuota": {1: {name: "hard", of: quantity, many: 'm'}},
		"LimitRange":    {1: {name: "limits", of: limit, many: 'l'}},
	}
)

// sent is the object of a kind in the body of a request.
func sent(kind string, body []byte) object {
	whole := message{1: {name: "metadata", of: metadata}, 2: {name: "spec", of: specs[kind]}}
	if kind == "Secret" {
		whole = message{1: whole[1], 3: {name: "type"}, 4: {name: "data", many: 'm'}} // stringData, as it is read
	}
	return decode(message{2: {name: "raw", of: whole}}, bytes.TrimPrefix(body, []byte("k8s\x00")))["raw"].(object)
}

func decode(m message, data []byte) object {
	o := object{}
	for len(data) > 0 {
		tag, n := binary.Uvarint(data)
		length, more := binary.Uvarint(data[n:])
		data = data[n+more:]
		if tag&7 != 2 { // a number, which none of these types needs
			continue
		}
		content := data[:length]
		data = data[length:]
		f, known := m[tag>>3]
		if !known {
			continue
		}
		read := func(content []byte) any {
			if f.of == nil {
				return string(content)
			}
			inner := decode(f.of, content)
			if text, is := inner["string"]; is { // a quantity
				return text
			}
			return inner
		}
		switch f.many {
		case 'm':
			if o[f.name] == nil {
				o[f.name] = object{}
			}
			pair := decode(message{1: {name: "key"}, 2: {name: "value", of: f.of}}, content)
			o[f.name].(object)[pair["key"].(string)] = pair["value"]
		case 'l':
			before, _ := o[f.name].([]any)
			o[f.name] = append(before, read(content))
		default:
			o[f.name] = read(content)
		}
	}
	return o
}
