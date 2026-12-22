package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
)

// MediaRef is the durable identity. Bytes, URLs and transfer credentials never
// belong to a graph. MIME is optional display metadata, never authority.
type MediaRef struct {
	AttachmentID string `json:"attachment_id" title:"附件标识" validate:"required"`
	Revision     string `json:"revision" title:"附件版本" validate:"required"`
	MediaType    string `json:"media_type" title:"素材类型" validate:"required,oneof=image video audio file"`
	MIME         string `json:"mime,omitempty" title:"媒体格式"`
}

type MediaLookup func(context.Context, string) (MediaRef, error)

// MediaInfo adds the authoritative byte size to a MediaRef so manual input can
// enforce a declared per-attachment size limit before a run starts. Size is
// read from the attachment service, never supplied by the caller.
type MediaInfo struct {
	MediaRef
	Size int64
}

type MediaInfoLookup func(context.Context, string) (MediaInfo, error)

func MediaSchema(kind string, list bool) map[string]any {
	var item map[string]any
	_ = json.Unmarshal(action.SchemaFor[MediaRef](), &item)
	item["title"] = "媒体素材"
	item["x-ainp-media"] = kind
	fields := item["properties"].(map[string]any)
	fields["attachment_id"].(map[string]any)["x-ainp-media"] = kind
	fields["media_type"].(map[string]any)["enum"] = []string{kind}
	if list {
		return map[string]any{"type": "array", "title": "媒体素材列表", "items": item}
	}
	return item
}

func (k MediaKind) ConfigSchema() json.RawMessage {
	var root map[string]any
	_ = json.Unmarshal(action.SchemaFor[mediaConfig](), &root)
	args := root["properties"].(map[string]any)["arguments"].(map[string]any)
	fields := args["properties"].(map[string]any)
	maps.DeleteFunc(fields, func(name string, _ any) bool { return !k.AllowsArgument(name) })
	if k.MaxCharacters > 0 {
		fields[k.InputField].(map[string]any)["maxLength"] = k.MaxCharacters
	}
	k.decorateAudioInput(fields)
	if k.ReferenceRules.Max == 0 {
		raw, _ := json.Marshal(root)
		return raw
	}
	refs := fields["references"].(map[string]any)
	refs["minItems"] = 1
	item := refs["items"].(map[string]any)
	delete(item, "required")
	props := item["properties"].(map[string]any)
	props["media_type"].(map[string]any)["enum"] = []string{k.ReferenceRules.MediaType}
	props["path"] = map[string]any{"type": "string", "title": "素材变量路径"}
	props["revision"].(map[string]any)["pattern"] = sha256Value.String()
	props["mime"].(map[string]any)["pattern"] = imageMIME.String()
	props["role"].(map[string]any)["enum"] = videoRoles
	item["oneOf"] = []any{
		map[string]any{"required": []string{"path"}, "propertyNames": map[string]any{"enum": []string{"path", "role"}}},
		map[string]any{"required": []string{"attachment_id", "revision", "media_type"}, "not": map[string]any{"required": []string{"path"}}},
	}
	raw, _ := json.Marshal(root)
	return raw
}

// decorateAudioInput attaches provider emotion-tag hints to the text/prompt
// field for speech and audio nodes only. Image and video prompt schemas stay
// unchanged: inline TTS tags are not a generic prompt feature.
func (k MediaKind) decorateAudioInput(fields map[string]any) {
	if k.ID != aimodel.ModelTypeSpeech && k.ID != aimodel.ModelTypeAudio {
		return
	}
	field, ok := fields[k.InputField].(map[string]any)
	if !ok {
		return
	}
	links := []map[string]string{}
	if k.ID == aimodel.ModelTypeSpeech {
		field["description"] = "可内联供应商情绪/富语言标签（如 [excited]、[sad]、[laughing]），随 text 原样透传、平台不解析不校验，用错或不支持的标签供应商可能忽略或原样朗读。"
		links = append(links,
			map[string]string{"label": "百炼情感与富语言标签", "url": aimodelruntime.BailianSpeechTagDoc},
			map[string]string{"label": "方舟豆包语音标签", "url": aimodelruntime.ArkSpeechTagDoc},
		)
	} else {
		field["description"] = "可内联方舟豆包语音标签（如 [excited]、[sad]、[laughing]），随 prompt 原样透传、平台不解析不校验，用错或不支持的标签供应商可能忽略或原样朗读。"
		links = append(links, map[string]string{"label": "方舟豆包语音标签", "url": aimodelruntime.ArkSpeechTagDoc})
	}
	field["x-ainp-doc-link"] = links
}

var sha256Value = regexp.MustCompile("^[0-9a-f]{64}$")
var imageMIME = regexp.MustCompile("^image/(jpeg|png|gif|webp)$")

func mediaArgs(n Node) map[string]any { args, _ := n.Config["arguments"].(map[string]any); return args }
func mediaItems(n Node) []any         { items, _ := mediaArgs(n)["references"].([]any); return items }

const MaxAgentAttachments = 4

var ErrAgentAttachmentSize = errors.New("素材超过 10 MiB，请压缩或替换后再试")

func agentConfigSchema() json.RawMessage {
	var root map[string]any
	_ = json.Unmarshal(action.SchemaFor[AgentConfig](), &root)
	args := root["properties"].(map[string]any)["arguments"].(map[string]any)
	refs := args["properties"].(map[string]any)["references"].(map[string]any)
	refs["minItems"], refs["maxItems"] = 1, MaxAgentAttachments
	item := refs["items"].(map[string]any)
	delete(item, "required")
	item["oneOf"] = []any{
		map[string]any{"required": []string{"path"}, "maxProperties": 1},
		map[string]any{"required": []string{"attachment_id", "revision", "media_type"}, "not": map[string]any{"required": []string{"path"}}},
	}
	raw, _ := json.Marshal(root)
	return raw
}

func validAgentFormat(kind, mime string) bool {
	if kind == "image" {
		return imageMIME.MatchString(mime)
	}
	if kind != "file" {
		return false
	}
	switch mime {
	case "application/pdf", "text/plain", "text/markdown", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return true
	}
	return false
}

// Keep the graph's ban on physical IDs everywhere except a closed, pinned
// reference in a generation or agent node. Check retained literals even when mapped.
func validateMediaConfig(n Node, scope *ItemScope) error {
	kind, media := MediaKindForNode(n.Type)
	rules := kind.ReferenceRules
	if media {
		mapping, _ := n.Config["mapping"].(map[string]any)
		for field := range mapping {
			if !kind.AllowsArgument(field) {
				return fmt.Errorf("mapping.%s：不支持的生成参数", field)
			}
		}
		if len(mediaItems(n)) > rules.Max {
			return fmt.Errorf("references：超过素材上限 %d", rules.Max)
		}
	}
	cfg := maps.Clone(n.Config)
	if args := maps.Clone(mediaArgs(n)); args != nil {
		delete(args, "references")
		cfg["arguments"] = args
	}
	raw, err := json.Marshal(n.Config)
	if err != nil {
		return err
	}
	if err = CheckMediaSnapshot(raw); err != nil {
		return err
	}
	if err := portable(cfg); err != nil {
		return err
	}
	for i, v := range mediaItems(n) {
		row, _ := v.(map[string]any)
		role, hasRole := row["role"].(string)
		if hasRole && !rules.AllowsRole(role) {
			return fmt.Errorf("references[%d].role：图片角色无效", i)
		}
		if path, ok := row["path"].(string); ok {
			if !ValidPath(path, scope) || len(row) > 1 && (!hasRole || len(row) != 2) || portable(path) != nil || strings.Contains(path, "${") {
				return fmt.Errorf("references[%d].path：素材路径无效", i)
			}
			continue
		}
		id, _ := row["attachment_id"].(string)
		rev, _ := row["revision"].(string)
		if n.Type == "agent" {
			kind, _ := row["media_type"].(string)
			mime, _ := row["mime"].(string)
			if !uuidValue.MatchString(id) || !sha256Value.MatchString(rev) || (kind != "image" && kind != "file") || row["mime"] != nil && !validAgentFormat(kind, mime) {
				return fmt.Errorf("references[%d]：请重新选择已固定版本的图片或文档", i)
			}
			continue
		}
		if !uuidValue.MatchString(id) || !sha256Value.MatchString(rev) || row["media_type"] != rules.MediaType || !validMIME(row) {
			return fmt.Errorf("references[%d]：请重新选择已固定版本的图片", i)
		}
	}
	return nil
}

func validMIME(row map[string]any) bool {
	mime, exists := row["mime"]
	text, _ := mime.(string)
	return !exists || imageMIME.MatchString(text)
}

// FixedMedia collects literals in both scopes, including temporarily shadowed
// values which the editor can restore by removing a whole-field binding.
func (g Graph) FixedMedia() ([]MediaRef, error) {
	var refs []MediaRef
	for _, n := range g.Nodes {
		if n.Type == "iteration" {
			cfg, err := ReadIteration(n)
			if err != nil {
				return nil, err
			}
			nested, err := cfg.Graph.FixedMedia()
			if err != nil {
				return nil, err
			}
			refs = append(refs, nested...)
		}
		if !IsMediaNode(n) && n.Type != "agent" {
			continue
		}
		for _, v := range mediaItems(n) {
			row, _ := v.(map[string]any)
			if _, dynamic := row["path"]; dynamic {
				continue
			}
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			var ref MediaRef
			if err = json.Unmarshal(raw, &ref); err != nil {
				return nil, err
			}
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

// Only an explicitly selected path can expand a group. Nested arrays in data
// are invalid. Never re-interpret path-shaped objects returned by a variable.
func (b *NodeBindings) mediaValues(n Node, input json.RawMessage, parents Outputs, scope ...*ItemScope) ([]any, error) {
	var out []any
	for i, v := range mediaItems(n) {
		source, _ := v.(map[string]any)
		path, dynamic := source["path"].(string)
		if !dynamic {
			out = append(out, v)
			continue
		}
		value, err := b.resolvePath(path, input, parents, false, scope...)
		if err != nil {
			return nil, fmt.Errorf("references[%d]：%w", i, err)
		}
		list, ok := value.([]any)
		if !ok {
			list = []any{value}
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("references[%d]：素材列表为空", i)
		}
		for _, item := range list {
			if role, ok := source["role"]; ok {
				row, object := item.(map[string]any)
				if id, legacy := item.(string); legacy {
					row = map[string]any{"attachment_id": id}
				} else if object {
					row = maps.Clone(row)
				} else {
					return nil, fmt.Errorf("references[%d]：素材类型无效", i)
				}
				row["role"] = role
				item = row
			}
			out = append(out, item)
		}
	}
	return out, nil
}

// PinMediaArguments runs before recording node input. Legacy IDs acquire their
// revision here and every supplied revision must match both current principals.
func PinMediaArguments(ctx context.Context, raw json.RawMessage, lookup MediaLookup) (json.RawMessage, error) {
	return pinReferences(ctx, raw, lookup, false)
}

func PinAgentArguments(ctx context.Context, raw json.RawMessage, lookup MediaLookup) (json.RawMessage, error) {
	return pinReferences(ctx, raw, lookup, true)
}

func pinReferences(ctx context.Context, raw json.RawMessage, lookup MediaLookup, agent bool) (json.RawMessage, error) {
	var args map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&args); err != nil {
		return nil, err
	}
	value, present := args["references"]
	if !present {
		return raw, nil
	}
	list, ok := value.([]any)
	if !ok {
		list = []any{value}
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("references：素材列表为空")
	}
	if agent && len(list) > MaxAgentAttachments {
		return nil, fmt.Errorf("references：图片与文档合计最多 4 个，请减少素材")
	}
	pinned := make([]MediaReference, 0, len(list))
	for i, item := range list {
		ref, err := pinReference(ctx, item, lookup, agent)
		if err != nil {
			return nil, fmt.Errorf("references[%d]：%w", i, err)
		}
		pinned = append(pinned, ref)
	}
	args["references"] = pinned
	return json.Marshal(args)
}

func pinReference(ctx context.Context, item any, lookup MediaLookup, agent bool) (MediaReference, error) {
	var ref MediaReference
	if id, legacy := item.(string); legacy {
		ref.AttachmentID = id
	} else {
		row, ok := item.(map[string]any)
		if agent && (!ok || row["role"] != nil || len(row) > 1 && (row["media_type"] == nil || row["revision"] == nil)) {
			return ref, fmt.Errorf("需要带版本的图片或文档")
		}
		if !ok || !agent && !validMIME(row) {
			return ref, fmt.Errorf("需要图片附件或附件标识")
		}
		for k, v := range row {
			// Generated items carry measured display metadata. Drop it when
			// pinning a reference, and never accept a delivery view here.
			switch k {
			case "width", "height", "file_size":
				num, ok := v.(json.Number)
				if size, err := num.Int64(); !ok || err != nil || size <= 0 {
					return ref, fmt.Errorf("素材元数据无效")
				}
				continue
			case "mime_type":
				if mime, ok := v.(string); !ok || mime != row["mime"] {
					return ref, fmt.Errorf("素材格式不符")
				}
				continue
			}
			text, ok := v.(string)
			if !ok || text == "" {
				return ref, fmt.Errorf("素材字段类型无效")
			}
			switch k {
			case "attachment_id", "revision", "role", "mime", "media_type":
			default:
				return ref, fmt.Errorf("素材含未授权字段")
			}
		}
		raw, _ := json.Marshal(row)
		if json.Unmarshal(raw, &ref) != nil || ref.MediaType != "" && (ref.MediaType != "image" && !(agent && ref.MediaType == "file") || ref.Revision == "") {
			return ref, fmt.Errorf("需要带版本的素材")
		}
	}
	if lookup == nil || !uuidValue.MatchString(ref.AttachmentID) {
		return ref, fmt.Errorf("附件标识无效或服务不可用")
	}
	actual, err := lookup(ctx, ref.AttachmentID)
	if errors.Is(err, ErrAgentAttachmentSize) {
		return ref, ErrAgentAttachmentSize
	}
	if err != nil || actual.AttachmentID != ref.AttachmentID || !sha256Value.MatchString(actual.Revision) {
		return ref, fmt.Errorf("附件已删除、未就绪或无权访问")
	}
	if agent {
		if !validAgentFormat(actual.MediaType, actual.MIME) || ref.MediaType != "" && ref.MediaType != actual.MediaType || ref.MIME != "" && ref.MIME != actual.MIME {
			return ref, fmt.Errorf("素材类型不符或文档格式不受支持")
		}
	} else if actual.MediaType != "image" || !imageMIME.MatchString(actual.MIME) || ref.MIME != "" && actual.MIME != ref.MIME {
		return ref, fmt.Errorf("图片类型或格式不符")
	}
	if ref.Revision != "" && actual.Revision != ref.Revision {
		return ref, fmt.Errorf("附件版本已失效，请重新选择")
	}
	ref.MediaRef = actual
	return ref, nil
}

var mediaArgumentTypes = func() map[string]any {
	var schema map[string]any
	_ = json.Unmarshal(action.SchemaFor[MediaArguments](), &schema)
	return schema["properties"].(map[string]any)
}()

// NewMediaRequest rejects explicit nulls, empty values and unknown fields before
// decoding into the typed contract, so they cannot silently become defaults.
func NewMediaRequest(n Node, raw json.RawMessage) (MediaRequest, error) {
	req := MediaRequest{Kind: n.Type, WaiveConfirmation: n.Config["waive_confirmation"] == true}
	kind, ok := MediaKindForNode(n.Type)
	if !ok || !req.WaiveConfirmation {
		return req, fmt.Errorf("请显式授权工作流执行付费生成")
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil || values == nil {
		return req, fmt.Errorf("生成参数格式无效")
	}
	for key, value := range values {
		if !kind.AllowsArgument(key) || string(value) == "null" || string(value) == `""` {
			return req, fmt.Errorf("%s：生成参数无效，请检查或移除该字段", key)
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req.Arguments); err != nil {
		if field, ok := err.(*json.UnmarshalTypeError); ok {
			return req, fmt.Errorf("%s：生成参数类型无效", field.Field)
		}
		return req, fmt.Errorf("references：生成参数含无效字段")
	}
	if _, present := values["references"]; present && len(req.Arguments.References) == 0 {
		return req, fmt.Errorf("references：素材列表为空")
	}
	if kind.MaxCharacters > 0 {
		if err := CheckMediaSnapshot(raw); err != nil {
			return req, err
		}
		var input string
		if json.Unmarshal(values[kind.InputField], &input) != nil || strings.TrimSpace(input) == "" || utf8.RuneCountInString(input) > kind.MaxCharacters {
			return req, fmt.Errorf("%s：内容为空或超过 %d 字符", kind.InputField, kind.MaxCharacters)
		}
	}
	if err := aimodelruntime.ValidateAudioInstruction(req.Arguments.Instruction); err != nil {
		return req, err
	}
	if len(req.Arguments.References) > kind.ReferenceRules.Max {
		return req, fmt.Errorf("references：素材数量超限")
	}
	// Older video inputs carry only the ID, revision and role.
	for i := range req.Arguments.References {
		if req.Arguments.References[i].MediaType == "" {
			req.Arguments.References[i].MediaType = kind.ReferenceRules.MediaType
		}
	}
	return req, nil
}

// ValidateMediaPaths uses the same reachability set as normal bindings. A
// script without a schema defers type checks to PinMediaArguments.
func (r *Registry) ValidateMediaPaths(g Graph, n Node, parents map[string]bool, scope *ItemScope, actions ActionSchema) error {
	if !IsMediaNode(n) && n.Type != "agent" {
		return nil
	}
	mapping, _ := n.Config["mapping"].(map[string]any)
	paths := map[string]string{}
	for field, raw := range mapping {
		path, _ := raw.(string)
		if n.Type != "agent" || field == "references" {
			paths[field] = path
		}
	}
	if _, mapped := mapping["references"]; !mapped {
		for i, v := range mediaItems(n) {
			row, _ := v.(map[string]any)
			if path, ok := row["path"].(string); ok {
				paths[fmt.Sprintf("references[%d]", i)] = path
			}
		}
	}
	if len(paths) == 0 {
		return nil
	}
	lookup := newOutputLookup(r, g, actions)
	for _, field := range slices.Sorted(maps.Keys(paths)) {
		path := paths[field]
		location := "mapping." + field
		if _, mapped := mapping[field]; !mapped {
			location = "arguments." + field
		}
		failure := func(err error) error { return &BindingError{Field: location, Path: path, Cause: err} }
		source, mapped := PathSource(path)
		if !ValidPath(path, scope) || mapped && !parents[source] {
			return failure(fmt.Errorf("节点 %s %s：来源不可达 (%s)", n.ID, field, path))
		}
		schema, ok := lookup.scopedPath(path, scope)
		if field == "references" || strings.HasPrefix(field, "references[") {
			if n.Type == "agent" {
				if !ok || !mediaSource(schema, true) {
					return failure(fmt.Errorf("节点 %s %s：需要图片、文档或其列表", n.ID, field))
				}
				continue
			}
			if !ok || !mediaSource(schema, false) {
				return failure(fmt.Errorf("节点 %s %s：需要图片、附件标识或其列表 (%s)", n.ID, field, path))
			}
			continue
		}
		target, _ := mediaArgumentTypes[field].(map[string]any)
		got, want := aggregateType(schema["type"]), aggregateType(target["type"])
		if !ok || got != "" && want != "" && got != want {
			return failure(fmt.Errorf("节点 %s %s：映射来源类型不符 (%s)", n.ID, field, path))
		}
	}
	return nil
}

func mediaSource(spec map[string]any, allowFiles bool) bool {
	if aggregateType(spec["type"]) == "array" {
		spec, _ = spec["items"].(map[string]any)
	}
	if kind, ok := spec["x-ainp-media"].(string); ok && kind != "image" && !(allowFiles && kind == "file") {
		return false
	}
	switch aggregateType(spec["type"]) {
	case "":
		return true
	case "string":
		return true
	case "object":
		props, _ := spec["properties"].(map[string]any)
		return props == nil || props["attachment_id"] != nil && props["images"] == nil && props["media"] == nil
	}
	return false
}

func (r *Registry) IterationScope(g Graph, path string, actions ActionSchema) *ItemScope {
	source, _ := r.pathSchema(g, path, actions)
	item, _ := source["items"].(map[string]any)
	return &ItemScope{Schema: item}
}

// AuthorizedMedia never derives attachment rights from a workflow link or
// from the union of two principals' permissions.
func AuthorizedMedia(ctx context.Context, lookup MediaLookup, owner, actor *auth.Context, id string) (MediaRef, error) {
	if lookup == nil || owner == nil || actor == nil || !owner.Authenticated || !actor.Authenticated || owner.Realm != auth.RealmTenant || actor.Realm != auth.RealmTenant || owner.TenantID == "" || owner.TenantID != actor.TenantID || owner.PrincipalID == "" || actor.PrincipalID == "" {
		return MediaRef{}, auth.ErrAuthorizationInvalid
	}
	first, err := lookup(auth.WithContext(ctx, owner), id)
	if err != nil {
		return MediaRef{}, err
	}
	second, err := lookup(auth.WithContext(ctx, actor), id)
	if err != nil || first != second || second.AttachmentID != id {
		return MediaRef{}, auth.ErrAuthorizationInvalid
	}
	return second, nil
}

// AuthorizedMediaInfo mirrors AuthorizedMedia for the size-aware input lookup.
// Both principals must independently see the same attachment facts.
func AuthorizedMediaInfo(ctx context.Context, lookup MediaInfoLookup, owner, actor *auth.Context, id string) (MediaInfo, error) {
	if lookup == nil || owner == nil || actor == nil || !owner.Authenticated || !actor.Authenticated || owner.Realm != auth.RealmTenant || actor.Realm != auth.RealmTenant || owner.TenantID == "" || owner.TenantID != actor.TenantID || owner.PrincipalID == "" || actor.PrincipalID == "" {
		return MediaInfo{}, auth.ErrAuthorizationInvalid
	}
	first, err := lookup(auth.WithContext(ctx, owner), id)
	if err != nil {
		return MediaInfo{}, err
	}
	second, err := lookup(auth.WithContext(ctx, actor), id)
	if err != nil || first != second || second.AttachmentID != id {
		return MediaInfo{}, auth.ErrAuthorizationInvalid
	}
	return second, nil
}

func hasReferenceMapping(n Node) bool {
	mapping, _ := n.Config["mapping"].(map[string]any)
	return mapping["references"] != nil
}

func (g Graph) UsesMedia() bool {
	for _, n := range g.Nodes {
		if n.Type == "http" {
			if fields, err := mediaURLFields(n.Config); err != nil || len(fields) > 0 {
				return true
			}
		}
		if IsMediaNode(n) || n.Type == "agent" && (len(mediaItems(n)) > 0 || hasReferenceMapping(n) || n.Config["knowledge_codes"] != nil) {
			return true
		}
		if n.Type == "iteration" {
			cfg, err := ReadIteration(n)
			if err == nil && cfg.Graph.UsesMedia() {
				return true
			}
		}
	}
	return false
}

// Reject common transfer payloads before recording external input, including
// debug fixtures. Plain business URLs outside MediaRef remain valid.
var unsafeMediaText = regexp.MustCompile(`(?i)(data:[^,]*;base64,|[?&](x-amz-signature|x-oss-signature|x-goog-signature|signature|access_token|token|sig|ossaccesskeyid|auth_key)=|^(iVBORw0KGgo|/9j/|R0lGOD|UklGR|T2dnUw|SUQz|ZkxhQw)[a-z0-9+/=]{16,})`)

func CheckMediaSnapshot(raw json.RawMessage) error {
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&value); err != nil {
		return err
	}
	var unsafe func(any) bool
	unsafe = func(v any) bool {
		switch x := v.(type) {
		case string:
			return unsafeMediaText.MatchString(x)
		case []any:
			for _, child := range x {
				if unsafe(child) {
					return true
				}
			}
		case map[string]any:
			for key, child := range x {
				if unsafeMediaText.MatchString(key) {
					return true
				}
				switch normalizeKey(key) {
				case "original_url", "url_expires_at", "original_url_expires_at":
					if child != nil {
						return true
					}
				case "base64", "b64_json", "download_url", "upload_url", "signed_url", "transfer_token", "object_key":
					return true
				}
				if unsafe(child) {
					return true
				}
			}
		}
		return false
	}
	if unsafe(value) {
		return fmt.Errorf("请先上传媒体附件，输入不能包含媒体字节或临时链接")
	}
	return nil
}
