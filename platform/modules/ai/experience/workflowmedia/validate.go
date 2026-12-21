package workflowmedia

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

var expression = regexp.MustCompile(`\$\{[^{}]+\}`)
var wholeExpression = regexp.MustCompile(`^\$\{[^{}]+\}$`)
var unavailable = errors.New("model_alias：请选择已启用、类型正确且有权使用的模型，或检查租户默认设置")

// Validate checks all known fields, even when another value is bound. Mapping
// takes precedence over retained literals, exactly as NodeBindings.Arguments does.
func (s *Service) Validate(ctx context.Context, n workflow.Node) error {
	literals, _ := n.Config["arguments"].(map[string]any)
	mapping, _ := n.Config["mapping"].(map[string]any)
	values := maps.Clone(literals)
	dynamic := map[string]bool{}
	for key := range mapping {
		dynamic[key] = true
		delete(values, key)
	}
	kind, ok := workflow.MediaKindForNode(n.Type)
	if !ok {
		return unavailable
	}
	if refs, ok := values["references"].([]any); ok && kind.ID == aimodel.ModelTypeImage {
		for _, v := range refs {
			row, _ := v.(map[string]any)
			if _, bound := row["path"]; bound {
				dynamic["references"] = true
				delete(values, "references")
				break
			}
		}
	}
	for key, value := range values {
		if str, ok := value.(string); ok && expression.MatchString(str) {
			if key == "model_alias" && !wholeExpression.MatchString(str) {
				return errors.New("model_alias：请绑定完整的模型别名，不能拼接文本")
			}
			dynamic[key] = true
			delete(values, key)
		}
	}
	_, _, err := s.resolve(ctx, n.Type, values, dynamic)
	return err
}

func (s *Service) resolve(ctx context.Context, kind string, values map[string]any, dynamic map[string]bool) (string, *aimodelruntime.GenerationTarget, error) {
	if !authorized(ctx) {
		return "", nil, unavailable
	}
	desc, ok := workflow.MediaKindForNode(kind)
	if !ok {
		return "", nil, unavailable
	}
	req := desc.Requirements()
	for key := range values {
		if !desc.AllowsArgument(key) {
			return "", nil, fmt.Errorf("%s：不支持的生成参数", key)
		}
	}
	for key := range dynamic {
		if !desc.AllowsArgument(key) {
			return "", nil, fmt.Errorf("%s：不支持的生成参数", key)
		}
	}
	if !dynamic[desc.InputField] {
		input, _ := values[desc.InputField].(string)
		if desc.MaxCharacters > 0 {
			if strings.TrimSpace(input) == "" || utf8.RuneCountInString(input) > desc.MaxCharacters {
				return "", nil, fmt.Errorf("%s：请填写非空文本，最多 %d 个字符", desc.InputField, desc.MaxCharacters)
			}
		} else if strings.TrimSpace(input) == "" || len(input) > 16000 {
			return "", nil, errors.New("prompt：请填写非空提示词，最多 16000 字节")
		}
	}
	value, explicit := values["model_alias"]
	if (explicit || dynamic["model_alias"]) && !auth.MustFromContext(ctx).HasPermission(AliasPermission) {
		return "", nil, unavailable
	}
	if dynamic["model_alias"] {
		models, err := s.Catalog(ctx)
		if err != nil {
			return "", nil, unavailable
		}
		var reason error
		for _, m := range models {
			if m.Kind != req.ModelType {
				continue
			}
			reason = checkFields(ctx, m, values, dynamic)
			if reason == nil {
				return "", nil, nil
			}
		}
		if reason != nil {
			return "", nil, reason
		}
		return "", nil, unavailable
	}
	alias, _ := value.(string)
	if !explicit {
		alias = s.defaultAlias(ctx, req.ModelType)
	}
	if strings.TrimSpace(alias) == "" || strings.TrimSpace(alias) != alias {
		return "", nil, unavailable
	}
	resolved, err := s.Models.Resolve(ctx, alias, req)
	if err != nil || resolved == nil || resolved.ModelType != req.ModelType {
		return "", nil, unavailable
	}
	model, target, err := aimodelruntime.ProjectGeneration(resolved)
	if err != nil {
		return "", nil, err
	}
	model = workflowModel(model)
	model.Alias = alias
	if err = checkFields(ctx, model, values, dynamic); err != nil {
		return "", nil, err
	}
	return alias, target, nil
}

func checkFields(ctx context.Context, model aimodelruntime.GenerationModel, values map[string]any, dynamic map[string]bool) (err error) {
	defer func() {
		var failure *aimodelruntime.MediaFailure
		if err == nil || errors.As(err, &failure) {
			return
		}
		parameter, _, hasField := strings.Cut(err.Error(), "：")
		parameter, _, _ = strings.Cut(parameter, "[")
		if hasField {
			safe := aimodelruntime.NewMediaFailure(ctx, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "request", Parameter: parameter}, model.Alias, auth.MustFromContext(ctx).TraceID)
			if safe.Parameter != "" {
				err = safe
			}
		}
	}()
	if model.Kind == aimodel.ModelTypeSpeech && model.Parameters["voice"].Default == nil && values["voice"] == nil && !dynamic["voice"] {
		return errors.New("voice：请填写方舟预置音色 ID")
	}
	if values["output_format"] == "ogg_opus" && values["sample_rate"] != nil && fmt.Sprint(values["sample_rate"]) != "48000" {
		return errors.New("sample_rate：ogg_opus 仅支持 48000 Hz")
	}
	if model.Kind == aimodel.ModelTypeVideo && (dynamic["references"] || values["references"] != nil) && (dynamic["ratio"] || values["ratio"] != nil) && !slices.ContainsFunc(model.Modes, func(m aimodelruntime.GenerationMode) bool { return m.MinImages > 0 && m.Ratio != "omit" }) {
		return errors.New("ratio：当前模型使用参考图时由首帧决定画幅，请移除宽高比")
	}
	if model.Kind == aimodel.ModelTypeVideo && !dynamic["references"] && values["references"] == nil &&
		!slices.ContainsFunc(model.Modes, func(m aimodelruntime.GenerationMode) bool { return m.MinImages == 0 }) {
		return errors.New("references：当前模型需要首帧图片")
	}
	for _, key := range slices.Sorted(maps.Keys(dynamic)) {
		if key == "model_alias" || key == "prompt" || key == "text" {
			continue
		}
		if _, ok := model.Parameters[key]; !ok {
			return unsupported(ctx, model, key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if key == "model_alias" || key == "prompt" || key == "text" {
			continue
		}
		field, ok := model.Parameters[key]
		if !ok {
			if model.Kind == aimodel.ModelTypeImage && (key == "size" || key == "aspect_ratio") {
				return aimodelruntime.NewMediaFailure(ctx, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Stage: "request", Parameter: key}, model.Alias, auth.MustFromContext(ctx).TraceID)
			}
			return unsupported(ctx, model, key)
		}
		v := values[key]
		switch field.Type {
		case "boolean":
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("%s：请选择开启、关闭或清除该设置", key)
			}
		case "string":
			text, ok := v.(string)
			if !ok || strings.TrimSpace(text) == "" || !field.MatchesText(text) {
				if key == "size" || key == "aspect_ratio" {
					f := aimodelruntime.NewMediaFailure(ctx, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Stage: "request", Parameter: key}, model.Alias, auth.MustFromContext(ctx).TraceID)
					if field.Sizing != nil {
						f.ReasonCode = "size"
						f.Localize(ctx)
						if (aimodelruntime.ImageSizing{Custom: true}).Matches(text) {
							f.Size = strings.ReplaceAll(text, "*", "x")
						}
						f.Recommended, _ = field.Default.(string)
						if f.Recommended == "" && len(field.Sizing.Presets) > 0 {
							f.Recommended = field.Sizing.Presets[0].Size
						}
					}
					return f
				}
				return fmt.Errorf("%s：请从当前模型的可用值中选择或清除该设置", key)
			}
		case "integer":
			raw, _ := json.Marshal(v)
			var number int
			if v == nil || json.Unmarshal(raw, &number) != nil || !slices.Contains(field.Special, number) && (number < field.Minimum || field.Maximum != 0 && number > field.Maximum) {
				extra := ""
				if len(field.Special) > 0 {
					extra = fmt.Sprintf("，或使用特殊值 %v", field.Special)
				}
				return fmt.Errorf("%s：请输入 %d–%d 的整数%s", key, field.Minimum, field.Maximum, extra)
			}
		case "array":
			if err := checkReferences(model, v, values["ratio"], dynamic != nil); err != nil {
				return err
			}
		default:
			return unsupported(ctx, model, key)
		}
	}
	return nil
}

func unsupported(ctx context.Context, model aimodelruntime.GenerationModel, key string) error {
	failure := aimodelruntime.NewMediaFailure(ctx, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorCapabilityNotSupported, Stage: "request", Parameter: key}, model.Alias, auth.MustFromContext(ctx).TraceID)
	if failure.Parameter == "" {
		return fmt.Errorf("%s：当前模型不支持此参数，请移除或切换模型", key)
	}
	return failure
}

func checkReferences(model aimodelruntime.GenerationModel, value, ratio any, draft bool) error {
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		return errors.New("references：请绑定非空图片列表，或移除此参数")
	}
	var roles []aimodelruntime.VideoReferenceRole
	seen := map[string]bool{}
	for i, item := range list {
		ref, _ := item.(map[string]any)
		id, _ := ref["attachment_id"].(string)
		rev, _ := ref["revision"].(string)
		path, bound := ref["path"].(string)
		if draft && bound && model.Kind == aimodel.ModelTypeVideo {
			if path == "" || len(ref) != 2 {
				return fmt.Errorf("references[%d]：请选择图片变量并指定角色", i)
			}
		} else if strings.TrimSpace(id) == "" || strings.TrimSpace(rev) == "" {
			return errors.New("references：请绑定带 attachment_id 与 revision 的授权图片")
		}
		fields := len(ref)
		if kind, ok := ref["media_type"]; ok {
			if kind != "image" {
				return fmt.Errorf("references[%d]：需要图片", i)
			}
			fields--
		}
		if mime, ok := ref["mime"]; ok {
			if mime != "image/png" && mime != "image/jpeg" && mime != "image/gif" && mime != "image/webp" {
				return fmt.Errorf("references[%d]：图片格式无效", i)
			}
			fields--
		}
		if model.Kind == aimodel.ModelTypeImage {
			if fields != 2 {
				return errors.New("references：图片生成仅接受附件标识与版本")
			}
			continue
		}
		role, _ := ref["role"].(string)
		source := id
		if bound {
			source = path
		}
		if role == "" || !bound && fields != 3 || seen[source] {
			return fmt.Errorf("references[%d]：请指定图片角色，同一素材不能重复使用", i)
		}
		seen[source] = true
		roles = append(roles, aimodelruntime.VideoReferenceRole(role))
	}
	for _, mode := range model.Modes {
		if len(list) < mode.MinImages || len(list) > mode.MaxImages {
			continue
		}
		// Frame slots are ordered and unique. An independent reference slot
		// accepts a list and repeats its role without reordering the images.
		matches := slices.Equal(roles, mode.Roles)
		if len(mode.Roles) == 1 && mode.Roles[0] == aimodelruntime.VideoReferenceImage {
			matches = !slices.ContainsFunc(roles, func(r aimodelruntime.VideoReferenceRole) bool { return r != aimodelruntime.VideoReferenceImage })
		}
		if !matches {
			continue
		}
		if mode.Ratio != "" && ratio != nil && (mode.Ratio == "omit" || ratio != mode.Ratio) {
			return errors.New("ratio：首帧决定画幅，请清除宽高比设置")
		}
		return nil
	}
	field := model.Parameters["references"]
	return fmt.Errorf("references：请使用 %d–%d 张模型支持的图片，尾帧必须排在首帧之后，参考图不能与首尾帧混用", field.Minimum, field.Maximum)
}
