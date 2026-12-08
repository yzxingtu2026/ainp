package tests

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

// A killed process leaves a running row before cutoff. The replacement worker
// starts before that cutoff and stays alive while its periodic sweep settles it.
func TestKilledWorkerOrphanRecoveredWithoutRestart(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_orphan_" + uuid.NewString()[:8]
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&ai.ModelInvocation{}); err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a"})
	guardedDB := tenant.GuardedDB(db)

	launch := func(mode string) (*exec.Cmd, io.WriteCloser, *bytes.Buffer) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestOrphanInvocationWorkerProcess$")
		cmd.Env = append(os.Environ(), "AINP_ORPHAN_SCHEMA="+schema, "AINP_ORPHAN_MODE="+mode)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stderr := new(bytes.Buffer)
		cmd.Stderr = stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil || !strings.Contains(line, "ORPHAN_READY") {
			t.Fatalf("%s worker startup: %v %q %s", mode, err, line, stderr.String())
		}
		return cmd, stdin, stderr
	}
	creator, creatorInput, _ := launch("create")
	if err := creator.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = creatorInput.Close()
	_ = creator.Wait()
	var orphan ai.ModelInvocation
	if err := guardedDB.WithContext(ctx).First(&orphan, "id = ?", "orphan-image").Error; err != nil {
		t.Fatal(err)
	}
	if orphan.Status != "running" {
		t.Fatalf("killed worker left status %s", orphan.Status)
	}

	replacement, replacementInput, replacementErr := launch("recover")
	t.Cleanup(func() { _ = replacementInput.Close(); _ = replacement.Process.Kill(); _ = replacement.Wait() })
	// The worker's startup sweep must leave this row alone until the cutoff.
	if err := guardedDB.WithContext(ctx).First(&orphan, "id = ?", "orphan-image").Error; err != nil {
		t.Fatal(err)
	}
	if orphan.Status != "running" {
		t.Fatalf("orphan recovered before cutoff: %s", orphan.Status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := guardedDB.WithContext(ctx).First(&orphan, "id = ?", "orphan-image").Error; err != nil {
			t.Fatal(err)
		}
		if orphan.Status == "unknown" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("running orphan did not settle without restarting replacement worker; worker: %s", replacementErr.String())
		}
		time.Sleep(40 * time.Millisecond)
	}
	if orphan.ErrorCategory != "provider_unavailable" || orphan.FinishedAt == nil {
		t.Fatalf("orphan completion facts: status=%s category=%s finished=%v", orphan.Status, orphan.ErrorCategory, orphan.FinishedAt)
	}
	finished := *orphan.FinishedAt
	time.Sleep(150 * time.Millisecond) // another sweep does not repeat the finish
	if err := guardedDB.WithContext(ctx).First(&orphan, "id = ?", "orphan-image").Error; err != nil {
		t.Fatal(err)
	}
	if orphan.FinishedAt == nil || !orphan.FinishedAt.Equal(finished) {
		t.Fatal("recovery replay changed settled invocation")
	}
	var active ai.ModelInvocation
	if err := guardedDB.WithContext(ctx).First(&active, "id = ?", "active-image").Error; err != nil {
		t.Fatal(err)
	}
	if active.Status != "running" {
		t.Fatalf("active invocation was recovered early: %s", active.Status)
	}
}

func TestOrphanInvocationWorkerProcess(t *testing.T) {
	schema, mode := os.Getenv("AINP_ORPHAN_SCHEMA"), os.Getenv("AINP_ORPHAN_MODE")
	if schema == "" || mode == "" {
		t.Skip("worker subprocess only")
	}
	db, err := database.Open(os.Getenv("AINP_TEST_DATABASE_DSN") + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "create" {
		ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a"})
		guardedDB := tenant.GuardedDB(db)
		started := time.Now().UTC().Add(-10*time.Minute + 2*time.Second)
		for _, item := range []struct {
			id      string
			started time.Time
		}{
			{"orphan-image", started}, {"active-image", time.Now().UTC()},
		} {
			row := ai.ModelInvocation{ID: item.id, TenantID: "tenant-a", UserID: "user-a", ModelAlias: "image-a", ProviderID: "provider-a", DeploymentID: "deployment-a", RemoteModelID: "image-model", Mode: "image", Status: "running", StartedAt: item.started, InputModalitiesJSON: json.RawMessage(`[]`)}
			if err := guardedDB.WithContext(ctx).Create(&row).Error; err != nil {
				t.Fatal(err)
			}
		}
		fmt.Println("ORPHAN_READY")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		return
	}
	service := ai.NewInvocationService(db, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &app.App{InvocationRecoveryInterval: 50 * time.Millisecond, RecoverStaleInvocations: func(ctx context.Context) error {
		err := service.RecoverStale(ctx, 10*time.Minute)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		return err
	}}
	if err := service.RecoverStale(ctx, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	a.StartInvocationRecovery(ctx)
	fmt.Println("ORPHAN_READY")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}
