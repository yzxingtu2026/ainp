package tests

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/imagegeneration"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"gorm.io/gorm"
)

// The three readers keep their Provider caches in separate OS processes. The
// image reader executes the same task executor used by an independent worker.
func TestSettingChangesReachWorkerAndBothAPIs(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_setting_topology_" + uuid.NewString()[:8]
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := system.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&tenant.Tenant{ID: "tenant-a", Name: "A", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TenantAccount{ID: "user-a", TenantID: "tenant-a", Username: "admin", PasswordHash: "x", Status: status.ActivationEnabled}).Error; err != nil {
		t.Fatal(err)
	}
	application := settingTopologyApp(t, db)
	writer := system.NewSettingService(db, application.Settings)
	writer.SetOutboxWriter(application.Outbox.Writer)
	actor := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a", Permissions: []string{system.ActionSettingList, system.ActionSettingUpdate}})
	update := func(key string, revision int, values string) {
		t.Helper()
		input := fmt.Sprintf(`{"key":%q,"revision":%d,"values":%s}`, key, revision, values)
		if _, err := writer.Update(actor, json.RawMessage(input)); err != nil {
			t.Fatal(err)
		}
	}
	update(imagegeneration.SettingKey, 0, `{"model_alias":"image-a"}`)
	apiA := startSettingReader(t, schema, "api")
	apiB := startSettingReader(t, schema, "api")
	worker := startSettingReader(t, schema, "worker")
	if got := apiA.probe(t); got != "20" {
		t.Fatalf("api A initial value: %s", got)
	}
	if got := apiB.probe(t); got != "20" {
		t.Fatalf("api B initial value: %s", got)
	}
	if got := worker.probe(t); got != "image-a" {
		t.Fatalf("worker initial image alias: %s", got)
	}
	update("general.preferences", 0, `{"page_size":30,"dark_mode":true,"language":"en-US","tags":[],"brand_color":"#112233","notes":""}`)
	update(imagegeneration.SettingKey, 1, `{"model_alias":"image-b"}`)
	changeDeadline := time.Now().Add(setting.CacheTTL - 500*time.Millisecond)
	for _, tc := range []struct {
		name   string
		reader *settingReader
		want   string
	}{
		{"api A", apiA, "30"}, {"api B", apiB, "30"}, {"worker image task", worker, "image-b"},
	} {
		for {
			if got := tc.reader.probe(t); got == tc.want {
				if time.Now().After(changeDeadline) {
					t.Fatalf("%s refreshed after the TTL fallback window", tc.name)
				}
				break
			} else if time.Now().After(changeDeadline) {
				t.Fatalf("%s did not consume invalidation before TTL: got %s, want %s", tc.name, got, tc.want)
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
}

type settingReader struct {
	stdin io.WriteCloser
	lines chan string
}

func startSettingReader(t *testing.T, schema, role string) *settingReader {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSettingTopologyReaderProcess$")
	command.Env = append(os.Environ(), "AINP_SETTING_TOPOLOGY_SCHEMA="+schema, "AINP_SETTING_TOPOLOGY_ROLE="+role)
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); cancel(); _ = command.Wait() })
	reader := &settingReader{stdin: stdin, lines: make(chan string, 16)}
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			reader.lines <- scanner.Text()
		}
		close(reader.lines)
	}()
	if got := reader.response(t); got != "READY" {
		t.Fatalf("reader %s startup: %s; %s", role, got, stderr.String())
	}
	return reader
}

func (r *settingReader) response(t *testing.T) string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case line, ok := <-r.lines:
			if !ok {
				t.Fatal("setting reader exited")
			}
			if strings.HasPrefix(line, "SETTING_TEST:") {
				return strings.TrimPrefix(line, "SETTING_TEST:")
			}
		case <-deadline:
			t.Fatal("setting reader timed out")
		}
	}
}

func (r *settingReader) probe(t *testing.T) string {
	t.Helper()
	if _, err := io.WriteString(r.stdin, "read\n"); err != nil {
		t.Fatal(err)
	}
	return r.response(t)
}

func settingTopologyApp(t *testing.T, db *gorm.DB) *app.App {
	t.Helper()
	a := app.New(&config.Config{}, db, nil, nil)
	attachStorage(t, a)
	runtime, err := outbox.NewRuntime(db, config.OutboxConfig{})
	if err != nil {
		t.Fatal(err)
	}
	a.Outbox = runtime
	if err := system.Register(a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestSettingTopologyReaderProcess(t *testing.T) {
	schema, role := os.Getenv("AINP_SETTING_TOPOLOGY_SCHEMA"), os.Getenv("AINP_SETTING_TOPOLOGY_ROLE")
	if schema == "" || role == "" {
		t.Skip("reader subprocess only")
	}
	db, err := database.Open(os.Getenv("AINP_TEST_DATABASE_DSN") + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	a := settingTopologyApp(t, db)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.SettingChangeWatcher.Start(ctx)
	actor := auth.WithContext(ctx, &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a", ClientSurface: auth.TenantConsoleSurface})
	imageBytes := new(bytes.Buffer)
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(imageBytes, img); err != nil {
		t.Fatal(err)
	}
	var captured string
	runtime := imageRuntimeFunc(func(_ context.Context, req aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		captured = req.ModelAlias
		return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{Data: append([]byte(nil), imageBytes.Bytes()...), MediaType: "image/png"}}}, nil
	})
	sequence := 0
	executor := imagegeneration.Executor(a.SettingValues, nil, runtime, func(_ context.Context, id, _, _ string, _ []byte) (string, string, error) { return id, "revision", nil }, func(context.Context) string { sequence++; return fmt.Sprintf("task-%d", sequence) })
	fmt.Println("SETTING_TEST:READY")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if role == "worker" {
			captured = ""
			if _, _, err := executor(actor, json.RawMessage(`{"prompt":"test"}`), nil); err != nil {
				t.Fatal(err)
			}
			fmt.Println("SETTING_TEST:" + captured)
			continue
		}
		value, err := a.SettingValues.Get(actor, "tenant-a", "general.preferences")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("SETTING_TEST:%v\n", value.Values["page_size"])
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}
