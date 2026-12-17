package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

type branchConfig struct {
	Condition string       `json:"condition,omitempty"`
	Match     string       `json:"match,omitempty"`
	Rules     []branchRule `json:"rules,omitempty"`
}

type branchRule struct {
	Left     string `json:"left"`
	Operator string `json:"operator"`
	Right    any    `json:"right,omitempty"`
}

func branchRules(n Node) (branchConfig, error) {
	var config branchConfig
	raw, err := json.Marshal(n.Config)
	if err != nil {
		return config, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&config); err != nil {
		return config, err
	}
	if _, legacy := n.Config["condition"]; legacy {
		config.Rules = []branchRule{{Left: config.Condition, Operator: "is_true"}}
	}
	if config.Match == "" {
		config.Match = "all"
	}
	return config, nil
}

// ValidateBranchPaths checks both operands against the allowed upstream nodes.
// Graph.Validate has already checked the rule shape against the registered schema.
func ValidateBranchPaths(n Node, parents map[string]bool, lang string, scope ...*ItemScope) error {
	return validateBranchPaths(n, parents, lang, nil, scope...)
}
func validateBranchPaths(n Node, parents map[string]bool, lang string, exists func(string) bool, scope ...*ItemScope) error {
	config, err := branchRules(n)
	if err != nil {
		return err
	}
	if expression.MatchString(config.Condition) {
		// The template validator checks the embedded path, not the wrapper.
		return nil
	}
	for i, r := range config.Rules {
		paths := []string{r.Left}
		if ref, ok := r.Right.(map[string]any); ok {
			path, _ := ref["path"].(string)
			paths = append(paths, path)
		}
		for j, path := range paths {
			source, mapped := PathSource(path)
			if !ValidPath(path, scope...) || (mapped && parents != nil && !parents[source]) || exists != nil && !exists(path) {
				field := fmt.Sprintf("rules[%d].left", i)
				if config.Condition != "" {
					field = "condition"
				} else if j == 1 {
					field = fmt.Sprintf("rules[%d].right.path", i)
				}
				return &BindingError{Field: field, Path: path, Cause: MappingPathError(lang, n.ID, path)}
			}
		}
	}
	return nil
}

type conditionResult struct {
	Left     any    `json:"left"`
	Operator string `json:"operator"`
	Right    any    `json:"right"`
	Result   bool   `json:"result"`
}

type BranchEvaluation struct {
	Match  string            `json:"match"`
	Rules  []conditionResult `json:"rules"`
	Result bool              `json:"result"`
}

func ruleError(lang, reason, node string, index int) error {
	key := "workflow.branch." + reason
	format := i18n.T(lang, key)
	if format == key {
		return fmt.Errorf("%s (%s, #%d)", key, node, index+1)
	}
	return fmt.Errorf(format, node, index+1)
}

// EvaluateBranch evaluates every condition so type errors and the inspector trace
// are independent of the order of the rules. The graph routes on Result alone.
func EvaluateBranch(n Node, input json.RawMessage, parents Outputs, lang string, scope ...*ItemScope) (BranchEvaluation, error) {
	return (*NodeBindings)(nil).EvaluateBranch(n, input, parents, lang, scope...)
}

func (b *NodeBindings) EvaluateBranch(n Node, input json.RawMessage, parents Outputs, lang string, scope ...*ItemScope) (BranchEvaluation, error) {
	config, err := branchRules(n)
	if err != nil {
		return BranchEvaluation{}, err
	}
	n.Type = "branch"
	fields, err := b.resolveTemplateFields(n, input, parents, scope...)
	if err != nil {
		return BranchEvaluation{}, err
	}
	trace := BranchEvaluation{Match: config.Match, Result: config.Match == "all"}
	for i, r := range config.Rules {
		left, template := fields["condition"]
		if !template {
			left, err = b.resolvePath(r.Left, input, parents, true, scope...)
			if err != nil {
				return trace, err
			}
		}
		right := r.Right
		if ref, ok := right.(map[string]any); ok {
			path, _ := ref["path"].(string)
			right, err = b.resolvePath(path, input, parents, true, scope...)
			if err != nil {
				return trace, err
			}
		}
		if value, ok := fields[rightField(i)]; ok {
			right = value
		}
		matched, reason := compareCondition(r.Operator, left, right)
		if reason != "" {
			return trace, ruleError(lang, reason, n.ID, i)
		}
		trace.Rules = append(trace.Rules, conditionResult{left, r.Operator, right, matched})
		if trace.Match == "all" {
			trace.Result = trace.Result && matched
		} else {
			trace.Result = trace.Result || matched
		}
	}
	return trace, nil
}

func compareCondition(op string, left, right any) (bool, string) {
	switch op {
	case "eq", "ne":
		return equalJSON(left, right) == (op == "eq"), ""
	case "empty", "not_empty":
		return emptyJSON(left) == (op == "empty"), ""
	case "is_true", "is_false":
		v, ok := left.(bool)
		if !ok {
			return false, "boolean"
		}
		return v == (op == "is_true"), ""
	case "gt", "gte", "lt", "lte":
		a, aOK := left.(json.Number)
		b, bOK := right.(json.Number)
		if !aOK || !bOK {
			return false, "number"
		}
		cmp := compareNumbers(a, b)
		switch op {
		case "gt":
			return cmp > 0, ""
		case "gte":
			return cmp >= 0, ""
		case "lt":
			return cmp < 0, ""
		default:
			return cmp <= 0, ""
		}
	case "contains", "not_contains", "starts_with", "ends_with":
		a, aOK := left.(string)
		b, bOK := right.(string)
		if !aOK || !bOK {
			return false, "text"
		}
		switch op {
		case "starts_with":
			return strings.HasPrefix(a, b), ""
		case "ends_with":
			return strings.HasSuffix(a, b), ""
		default:
			return strings.Contains(a, b) == (op == "contains"), ""
		}
	default:
		return false, "operator"
	}
}

func emptyJSON(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	default:
		return false
	}
}

// Compare decimal significands at the same scale without expanding a possibly
// enormous exponent or rounding a large integer through float64.
func decimalParts(n json.Number) (sign int, order *big.Int, digits string) {
	s := strings.TrimPrefix(n.String(), "-")
	mantissa, exponent, _ := strings.Cut(strings.ToLower(s), "e")
	order = new(big.Int)
	if exponent != "" {
		order.SetString(exponent, 10)
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return 0, order, ""
	}
	order.Add(order, big.NewInt(int64(len(digits)-len(fraction))))
	sign = 1
	if strings.HasPrefix(n.String(), "-") {
		sign = -1
	}
	return sign, order, strings.TrimRight(digits, "0")
}

func compareNumbers(a, b json.Number) int {
	as, ao, ad := decimalParts(a)
	bs, bo, bd := decimalParts(b)
	if as != bs {
		return as - bs
	}
	if as == 0 {
		return 0
	}
	if c := ao.Cmp(bo); c != 0 {
		return as * c
	}
	return as * strings.Compare(ad, bd)
}

func equalJSON(a, b any) bool {
	switch v := a.(type) {
	case json.Number:
		w, ok := b.(json.Number)
		return ok && compareNumbers(v, w) == 0
	case []any:
		w, ok := b.([]any)
		return ok && slices.EqualFunc(v, w, equalJSON)
	case map[string]any:
		w, ok := b.(map[string]any)
		if !ok || len(v) != len(w) {
			return false
		}
		for k, x := range v {
			y, found := w[k]
			if !found || !equalJSON(x, y) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}
