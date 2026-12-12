package tests

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/response"
	"github.com/yzxingtu2026/ainp/platform/framework/validation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
)

func TestValidationFieldResponseKeepsSpecificRuleAndLocalizesGenericRule(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, language, key, message, want string
	}{
		{"specific generic key", i18n.LangZhCN, "validation.invalid", "must start with a lowercase letter", "must start with a lowercase letter"},
		{"empty generic key", i18n.LangZhCN, "validation.invalid", "", "字段值不正确"},
		{"dedicated Chinese key", i18n.LangZhCN, "validation.alias_code_format", "fallback", "须以小写字母开头"},
		{"dedicated English key", i18n.LangEn, "validation.alias_code_format", "fallback", "must start with a lowercase letter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := errs.ValidationKey("common.validation_failed", "validation failed", errs.FieldError{Field: "code", Message: tc.message, MessageKey: tc.key})
			field := responseField(t, tc.language, failure)
			if field.Field != "code" || field.MessageKey != tc.key || !strings.Contains(field.Message, tc.want) {
				t.Fatalf("unexpected field response: %#v", field)
			}
		})
	}
}

func TestUnmappedValidationRuleUsesGenericTranslation(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	type request struct {
		Code string `json:"code" validate:"alpha"`
	}
	failure := validation.Struct(request{Code: "abc1"})
	field := responseField(t, i18n.LangZhCN, failure)
	if field.MessageKey != "validation.invalid" || field.Message != "字段值不正确" {
		t.Fatalf("unmapped rule lost its generic translation: %#v", field)
	}
}

func TestAliasCodeResponseShowsLocalizedRule(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	service := modelruntime.NewService(nil, nil, nil)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-test"})
	for _, code := range []string{"Doubao-Seedance-2.5-flash", "bad!code"} {
		_, err := service.UpsertAlias(ctx, modelruntime.AliasUpsertRequest{Code: code, DeploymentID: "unused"})
		if err == nil {
			t.Fatalf("invalid alias %q was accepted", code)
		}
		field := responseField(t, i18n.LangZhCN, err)
		if field.MessageKey != "validation.alias_code_format" || !strings.Contains(field.Message, "点、下划线或连字符") || !strings.Contains(field.Message, "1–64") {
			t.Fatalf("alias %q has no localized rule: %#v", code, field)
		}
	}
}

func responseField(t *testing.T, language string, failure error) errs.FieldError {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/", nil)
	ctx.Request = ctx.Request.WithContext(auth.WithContext(ctx.Request.Context(), &auth.Context{Language: language}))
	response.Fail(ctx, failure)
	var envelope struct {
		Data struct {
			Fields []errs.FieldError `json:"fields"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Data.Fields) != 1 {
		t.Fatalf("unexpected field count: %s", recorder.Body.String())
	}
	return envelope.Data.Fields[0]
}
