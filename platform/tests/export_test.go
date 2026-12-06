package tests

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/export"
	"github.com/yzxingtu2026/ainp/platform/framework/httpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/notification"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access"
)

type sliceExportRows struct {
	columns []export.ExportColumn
	rows    []map[string]any
	index   int
}

func (s *sliceExportRows) Columns() []export.ExportColumn { return s.columns }
func (s *sliceExportRows) Next(context.Context) (map[string]any, bool, error) {
	if s.index == len(s.rows) {
		return nil, false, nil
	}
	row := s.rows[s.index]
	s.index++
	return row, true, nil
}

func TestExportRegistryAndEmptyCSV(t *testing.T) {
	r := export.NewRegistry()
	if err := r.Register(export.CSV{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(export.CSV{}); err == nil {
		t.Fatal("duplicate format accepted")
	}
	var output bytes.Buffer
	rows := &sliceExportRows{columns: []export.ExportColumn{{Header: "姓名", Field: "name"}}}
	if err := (export.CSV{}).Export(context.Background(), &output, rows); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(output.Bytes(), []byte{0xef, 0xbb, 0xbf}) {
		t.Fatal("missing UTF-8 BOM")
	}
	records, err := csv.NewReader(bytes.NewReader(output.Bytes()[3:])).ReadAll()
	if err != nil || len(records) != 1 || records[0][0] != "姓名" {
		t.Fatalf("empty export: %v %v", records, err)
	}
}

func TestExportBatchCursorNoLossOrDuplication(t *testing.T) {
	const total = 2501
	maxRequested := 0
	iterator := &export.BatchIterator{Fields: []export.ExportColumn{{Header: "ID", Field: "id"}}, BatchSize: 500,
		Fetch: func(_ context.Context, cursor string, limit int) ([]map[string]any, string, error) {
			if limit > maxRequested {
				maxRequested = limit
			}
			start := 0
			if cursor != "" {
				_, _ = fmt.Sscan(cursor, &start)
			}
			rows := make([]map[string]any, 0, limit)
			for id := start; id < total && len(rows) < limit; id++ {
				rows = append(rows, map[string]any{"id": id})
			}
			return rows, fmt.Sprint(start + len(rows)), nil
		}}
	seen := make(map[int]bool)
	for {
		row, ok, err := iterator.Next(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		id := row["id"].(int)
		if seen[id] {
			t.Fatalf("duplicate row %d", id)
		}
		seen[id] = true
	}
	if len(seen) != total || maxRequested != 500 {
		t.Fatalf("got %d rows with batch size %d", len(seen), maxRequested)
	}
}

func TestExportXLSXSheetRolloverAndFormatter(t *testing.T) {
	rows := &sliceExportRows{columns: []export.ExportColumn{{Header: "Value", Field: "value", Formatter: func(v any) any { return strings.ToUpper(v.(string)) }}}, rows: []map[string]any{
		{"value": "a"}, {"value": "b"}, {"value": "c"}, {"value": "d"}, {"value": "e"},
	}}
	var output bytes.Buffer
	if err := (export.XLSX{SheetRows: 3}).Export(context.Background(), &output, rows); err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(output.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	if len(book.GetSheetList()) != 3 {
		t.Fatalf("sheets = %d", len(book.GetSheetList()))
	}
	first, err := book.GetCellValue("Sheet1", "A2")
	if err != nil || first != "A" {
		t.Fatalf("first cell = %q: %v", first, err)
	}
	last, err := book.GetCellValue("Sheet3", "A2")
	if err != nil || last != "E" {
		t.Fatalf("last cell = %q: %v", last, err)
	}
}

func TestExportStopsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	iterator := &export.BatchIterator{Fields: []export.ExportColumn{{Header: "A", Field: "a"}}, Fetch: func(context.Context, string, int) ([]map[string]any, string, error) {
		t.Fatal("fetch called")
		return nil, "", nil
	}}
	if _, _, err := iterator.Next(ctx); err == nil {
		t.Fatal("expected cancellation")
	}
	if err := (export.CSV{}).Export(ctx, io.Discard, iterator); err == nil {
		t.Fatal("expected cancellation")
	}
}

func TestAccountExportRejectsUnknownFormatBeforeOpeningData(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := a.RegisterCapability(capability.Capability{ID: "system"}); err != nil {
		t.Fatal(err)
	}
	if err := access.RegisterAccountExportAction(a, access.NewAccountService(nil, nil)); err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", ClientSurface: auth.TenantConsoleSurface, Permissions: []string{access.ActionAccountList}})
	_, err := a.Actions.Invoke(ctx, "system.account_export", []byte(`{"format":"pdf","visible_columns":["username"]}`))
	if appErr, ok := errs.AsAppError(err); !ok || appErr.Code != errs.CodeValidation {
		t.Fatalf("invalid format error = %v", err)
	}
	for _, input := range []string{
		`{"format":"csv","status":"unknown"}`,
		`{"format":"csv","sort_by":"password_hash"}`,
		`{"format":"csv","visible_columns":[]}`,
	} {
		_, err := a.Actions.Invoke(ctx, "system.account_export", []byte(input))
		if appErr, ok := errs.AsAppError(err); !ok || appErr.Code != errs.CodeValidation {
			t.Fatalf("input %s error = %v", input, err)
		}
	}
}

func TestExportNotificationRendersAttachmentRoute(t *testing.T) {
	resolver := notification.NewTemplateResolver(notification.NewRenderer(), nil)
	result, err := resolver.Render(&notification.ResolveResult{InApp: &notification.InAppTemplate{
		Title: "Export ready", Action: &notification.ActionDescriptor{Type: "route", Target: "/system/attachments?download={{.attachment_id}}"},
	}}, map[string]any{"attachment_id": "attachment-123"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Action == nil || result.Action.Target != "/system/attachments?download=attachment-123" {
		t.Fatalf("action = %#v", result.Action)
	}
}

func TestBinaryActionWritesRFC5987Download(t *testing.T) {
	registry := action.NewRegistry(nil, nil)
	if err := registry.Register(action.Action{ID: "demo.export", Handler: func(context.Context, json.RawMessage) (any, error) {
		return action.BinaryResult{ContentType: "text/csv; charset=utf-8", Filename: "账号列表.csv", Write: func(_ context.Context, w io.Writer) error { _, err := io.WriteString(w, "content"); return err }}, nil
	}, Meta: action.Metadata{Capability: "demo", Access: action.AccessPublic, HTTP: &action.HTTPMeta{Method: "GET", Path: "/export"}}}); err != nil {
		t.Fatal(err)
	}
	installed := true
	server := httpserver.New(httpserver.Options{Installed: &installed, Actions: registry})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/export", nil))
	if response.Code != http.StatusOK || response.Body.String() != "content" {
		t.Fatalf("response = %d %q", response.Code, response.Body.String())
	}
	if got := response.Header().Get("Content-Disposition"); !strings.Contains(got, "filename*=UTF-8''%E8%B4%A6") {
		t.Fatalf("disposition = %q", got)
	}
}
