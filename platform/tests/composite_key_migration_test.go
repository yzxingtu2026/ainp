package tests

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access/model"
	"gorm.io/gorm/schema"
)

// Check the DDL forms used by the platform, in statement order. A key in a
// different file (even an earlier one) cannot protect a baselined installation.
func TestCompositeKeyMigrationCoverage(t *testing.T) {
	known, err := migrations.Load()
	if err != nil {
		t.Fatal(err)
	}
	comment := regexp.MustCompile(`(?m)--.*$|(?s:/\*.*?\*/)`)
	space := regexp.MustCompile(`\s+`)
	normalize := func(sql string) string {
		return strings.ToLower(space.ReplaceAllString(comment.ReplaceAllString(sql, ""), ""))
	}
	refs := regexp.MustCompile(`references(\w+)\((\w+(?:,\w+)+)\)`)
	guardDDL := regexp.MustCompile(`createuniqueindexifnotexists\w+on\w+\(\w+(?:,\w+)+\);`)
	check := func(name, sql string) {
		sql = normalize(sql)
		for _, match := range refs.FindAllStringSubmatchIndex(sql, -1) {
			table, columns := sql[match[2]:match[3]], sql[match[4]:match[5]]
			before := sql[:match[0]]
			key := table + `\(` + columns + `\);`
			index := regexp.MustCompile(`createuniqueindexifnotexists\w+on` + key)
			inline := regexp.MustCompile(`createtable(?:ifnotexists)?` + table + `\([^;]*(?:unique|primarykey)\(` + columns + `\)`)
			if !index.MatchString(before) && !inline.MatchString(before) {
				t.Errorf("%s lacks a local unique key before REFERENCES %s(%s)", name, table, columns)
			}
		}
	}
	for _, m := range known {
		if fmt.Sprintf("%x", sha256.Sum256([]byte(m.SQL))) != m.Checksum {
			t.Fatalf("%s: guard must not alter published SQL or checksum", m.Name)
		}
		guard, err := os.ReadFile(filepath.Join("../migrations/guards", m.Name))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if guardDDL.ReplaceAllString(normalize(string(guard)), "") != "" {
			t.Errorf("%s: guards may only add unconditional unique indexes with IF NOT EXISTS", m.Name)
		}
		check(m.Name, string(guard)+"\n"+m.SQL)
	}
	down, err := filepath.Glob("../migrations/down/*.sql")
	if err != nil || len(down) == 0 {
		t.Fatalf("list down scripts: %v", err)
	}
	for _, name := range down {
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		check(name, string(body))
	}
}

func TestCompositeKeyModelsMatch0028(t *testing.T) {
	m, err := migrations.Find(28)
	if err != nil {
		t.Fatal(err)
	}
	parents := make(map[string]bool)
	for _, match := range regexp.MustCompile(`ON (\w+) \(tenant_id, id\);`).FindAllStringSubmatch(m.SQL, -1) {
		parents[match[1]] = true
	}
	if len(parents) != 15 || !parents["users"] || !parents["ai_assistant_streams"] {
		t.Fatalf("unexpected 0028 parents: %v", parents)
	}
	delete(parents, "ai_assistant_streams") // retired by 0074
	delete(parents, "users")
	parents["tenant_accounts"] = true // renamed by 0054
	for _, value := range []any{
		model.TenantAccount{}, model.Role{}, ai.Agent{}, ai.AgentVersion{},
		ai.Conversation{}, ai.ConversationMessage{}, ai.ContextSnapshot{},
		ai.AgentRun{}, ai.AgentStep{}, ai.ToolScope{}, ai.ToolConfirmation{},
		ai.ToolInvocation{}, job.Run{}, outbox.Event{},
	} {
		s, err := schema.Parse(value, &sync.Map{}, schema.NamingStrategy{})
		if err != nil {
			t.Fatal(err)
		}
		if !parents[s.Table] {
			t.Fatalf("unexpected model table %s", s.Table)
		}
		delete(parents, s.Table)
		index := s.LookIndex("ux_" + s.Table + "_tenant_id")
		if index == nil || index.Class != "UNIQUE" || index.Where != "" || len(index.Fields) != 2 ||
			index.Fields[0].DBName != "tenant_id" || index.Fields[1].DBName != "id" {
			t.Errorf("%s lacks the 0028 unique (tenant_id, id) model index", s.Table)
		}
	}
	if len(parents) != 0 {
		t.Errorf("unchecked 0028 tables: %v", parents)
	}
}
