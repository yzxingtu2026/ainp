package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
	"gopkg.in/yaml.v3"
)

var ErrInvalidSpec = errors.New("OpenAPI 文档格式或操作定义无效")

type Security struct {
	Mode string `json:"mode"`
	Key  string `json:"key,omitempty"`
}
type Operation struct {
	Method     string            `json:"method"`
	Path       string            `json:"path"`
	Parameters map[string]string `json:"parameters,omitempty"`
	Body       bool              `json:"body,omitempty"`
	Security   Security          `json:"security"`
}

type object = map[string]any

func obj(v any) object { m, _ := v.(map[string]any); return m }
func str(v any) string { s, _ := v.(string); return s }

// Resolve document-local components only. Expansion is bounded even for an
// acyclic graph of repeated references. No resolver performs network I/O.
func expand(v any, root object, depth int, budget *int) (any, error) {
	*budget--
	if depth > 48 || *budget < 0 {
		return nil, ErrInvalidSpec
	}
	switch x := v.(type) {
	case object:
		if ref, ok := x["$ref"]; ok {
			path := str(ref)
			if !strings.HasPrefix(path, "#/components/") || len(x) != 1 {
				return nil, ErrInvalidSpec
			}
			var target any = root
			for _, piece := range strings.Split(path[2:], "/") {
				target = obj(target)[strings.ReplaceAll(strings.ReplaceAll(piece, "~1", "/"), "~0", "~")]
			}
			if target == nil {
				return nil, ErrInvalidSpec
			}
			return expand(target, root, depth+1, budget)
		}
		out := object{}
		for k, child := range x {
			next, err := expand(child, root, depth+1, budget)
			if err != nil {
				return nil, err
			}
			out[k] = next
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, child := range x {
			next, err := expand(child, root, depth+1, budget)
			if err != nil {
				return nil, err
			}
			out[i] = next
		}
		return out, nil
	default:
		return v, nil
	}
}

// Exactly one supported scheme (or an explicitly public operation) has an
// unambiguous binding to the connector's single credential.
func security(v any, schemes object) (Security, bool) {
	if v == nil {
		return Security{}, true
	}
	list, ok := v.([]any)
	if !ok {
		return Security{}, false
	}
	if len(list) == 0 {
		return Security{}, true
	}
	if len(list) != 1 || obj(list[0]) == nil {
		return Security{}, false
	}
	if len(obj(list[0])) == 0 {
		return Security{}, true
	}
	if len(obj(list[0])) != 1 {
		return Security{}, false
	}
	for name := range obj(list[0]) {
		scheme := obj(schemes[name])
		if scheme["type"] == "http" && strings.EqualFold(str(scheme["scheme"]), "bearer") {
			return Security{Mode: "bearer"}, true
		}
		key, mode := str(scheme["name"]), str(scheme["in"])
		if scheme["type"] == "apiKey" && (mode == "header" || mode == "query") && (httpnode.Credential{Mode: mode, Key: key}).Valid() {
			return Security{Mode: mode, Key: key}, true
		}
	}
	return Security{}, false
}
func validPath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#%\\") || strings.Contains(path, "//") {
		return false
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func operation(root, item, def object, path, method string, budget *int) (Capability, bool, error) {
	name := str(def["operationId"])
	if name == "" {
		return Capability{}, false, nil
	}
	auth := root["security"]
	if override, ok := def["security"]; ok {
		if override == nil {
			return Capability{}, false, ErrInvalidSpec
		}
		auth = override
	}
	binding, ok := security(auth, obj(obj(root["components"])["securitySchemes"]))
	if !ok {
		return Capability{}, false, nil
	}
	op := &Operation{Path: path, Method: method, Security: binding, Parameters: map[string]string{}}
	props := object{}
	required := map[string]bool{}
	for _, source := range []object{item, def} {
		values, ok := source["parameters"].([]any)
		if !ok && source["parameters"] != nil {
			return Capability{}, false, ErrInvalidSpec
		}
		for _, value := range values {
			resolved, err := expand(value, root, 0, budget)
			if err != nil {
				return Capability{}, false, err
			}
			p := obj(resolved)
			key, loc := str(p["name"]), str(p["in"])
			schema := obj(p["schema"])
			if loc != "query" && loc != "path" && loc != "header" {
				return Capability{}, false, nil
			}
			if key == "" || schema == nil || (loc == "path" && !strings.Contains(path, "{"+key+"}")) {
				return Capability{}, false, ErrInvalidSpec
			}
			if existing := op.Parameters[key]; existing != "" && existing != loc {
				return Capability{}, false, nil
			}
			if loc != "path" && (httpnode.ValidateField(key, "", loc == "header") != nil || strings.EqualFold(key, binding.Key)) {
				return Capability{}, false, nil
			}
			switch str(schema["type"]) {
			case "string", "integer", "number", "boolean":
			default:
				return Capability{}, false, nil
			}
			props[key] = schema
			op.Parameters[key] = loc
			required[key] = p["required"] == true || loc == "path"
		}
	}
	probe := path
	for key, loc := range op.Parameters {
		if loc == "path" {
			probe = strings.ReplaceAll(probe, "{"+key+"}", "x")
		}
	}
	if strings.ContainsAny(probe, "{}") {
		return Capability{}, false, ErrInvalidSpec
	}
	if body, ok := def["requestBody"]; ok {
		resolved, err := expand(body, root, 0, budget)
		if err != nil {
			return Capability{}, false, err
		}
		b := obj(resolved)
		schema := obj(obj(obj(b["content"])["application/json"])["schema"])
		if schema == nil || props["body"] != nil {
			return Capability{}, false, nil
		}
		op.Body = true
		props["body"] = schema
		required["body"] = b["required"] == true
	}
	schema := object{"type": "object", "properties": props, "additionalProperties": false}
	var keys []string
	for k, needed := range required {
		if needed {
			keys = append(keys, k)
		}
	}
	if len(keys) > 0 {
		sort.Strings(keys)
		schema["required"] = keys
	}
	risk := "medium"
	if method == "GET" || method == "HEAD" {
		risk = "low"
	}
	desc := str(def["summary"])
	if desc == "" {
		desc = str(def["description"])
	}
	cap, err := newCapability(name, desc, risk, schema, op)
	return cap, true, err
}
func ImportOpenAPI(raw []byte) ([]Capability, error) {
	if len(raw) == 0 || len(raw) > 1<<20 {
		return nil, ErrInvalidSpec
	}
	var root object
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&root) != nil || !(strings.HasPrefix(str(root["openapi"]), "3.0.") || strings.HasPrefix(str(root["openapi"]), "3.1.")) || obj(root["paths"]) == nil {
		return nil, ErrInvalidSpec
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, ErrInvalidSpec
	}
	// Normalize YAML scalars and reject non-string mapping keys.
	normalized, err := json.Marshal(root)
	if err != nil {
		return nil, ErrInvalidSpec
	}
	root = nil
	d := json.NewDecoder(bytes.NewReader(normalized))
	d.UseNumber()
	if d.Decode(&root) != nil {
		return nil, ErrInvalidSpec
	}
	caps := []Capability{}
	names := map[string]bool{}
	budget := 64000
	for path, entry := range obj(root["paths"]) {
		if !validPath(path) || obj(entry) == nil {
			return nil, ErrInvalidSpec
		}
		item := obj(entry)
		for _, method := range []string{"get", "head", "post", "put", "patch", "delete"} {
			v, ok := item[method]
			if !ok {
				continue
			}
			if obj(v) == nil {
				return nil, ErrInvalidSpec
			}
			cap, include, err := operation(root, item, obj(v), path, strings.ToUpper(method), &budget)
			if err != nil {
				return nil, err
			}
			if !include {
				continue
			}
			if names[cap.Name] || len(caps) >= MaxCapabilities {
				return nil, ErrInvalidSpec
			}
			caps = append(caps, cap)
			names[cap.Name] = true
		}
	}
	sort.Slice(caps, func(i, j int) bool { return caps[i].Name < caps[j].Name })
	return caps, nil
}

func (op Operation) Call(ctx context.Context, base, name string, cred httpnode.Credential, args map[string]any) (httpnode.Result, error) {
	path := op.Path
	cfg := httpnode.Config{Method: op.Method, Query: map[string]string{}, Headers: map[string]string{}}
	if op.Security.Mode != "" {
		if cred.Value == "" || cred.Mode != op.Security.Mode || cred.Key != op.Security.Key {
			return httpnode.Result{}, errors.New("连接器凭据与接口认证方式不匹配")
		}
		cfg.CredentialName = name
	} else {
		cred = httpnode.Credential{}
	}
	for key, v := range args {
		scalar := fmt.Sprint(v)
		switch op.Parameters[key] {
		case "query":
			cfg.Query[key] = scalar
		case "header":
			cfg.Headers[key] = scalar
		case "path":
			if scalar == "" || scalar == "." || scalar == ".." || strings.ContainsAny(scalar, "/\\%") {
				return httpnode.Result{}, errors.New("连接器路径参数无效")
			}
			path = strings.ReplaceAll(path, "{"+key+"}", url.PathEscape(scalar))
		default:
			if key != "body" || !op.Body {
				return httpnode.Result{}, errors.New("连接器操作参数无效")
			}
			cfg.BodyType = "json"
			cfg.Body = v
		}
	}
	cfg.URL = strings.TrimRight(base, "/") + path
	return httpnode.ExecuteConnector(ctx, cfg, cred)
}
