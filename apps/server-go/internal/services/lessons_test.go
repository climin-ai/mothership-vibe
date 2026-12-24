package services

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func strPtrService(s string) *string { return &s }

func TestReportModelRolesReadsCodeAndForceSnapshots(t *testing.T) {
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	svc := NewReportsService(q, nil)
	ctx := context.Background()
	rolesJSON := `{"memory":{"provider_id":"prov_mem","model_id":"mem-model"}}`
	now := reportNow()
	if err := q.CreateSession(ctx, &db.Session{
		ID: "sess_code_roles", Kind: "code", ModelID: "exec", Mode: "build",
		CreatedAt: now, UpdatedAt: now, LastActivityAt: now, ModelRolesJSON: &rolesJSON,
	}); err != nil {
		t.Fatalf("CreateSession code: %v", err)
	}
	codeRoles := svc.reportModelRoles(ctx, &ReportDTO{SessionID: "sess_code_roles", Kind: ReportKindCode})
	if codeRoles == nil || codeRoles.Memory == nil || codeRoles.Memory.ProviderID != "prov_mem" ||
		codeRoles.Memory.ModelID != "mem-model" {
		t.Fatalf("code roles = %+v", codeRoles)
	}

	wsID := "ws_roles"
	if err := q.CreateWorkspace(ctx, &db.Workspace{
		ID: wsID, Name: "roles", Slug: "roles", LocalPath: t.TempDir(),
		DefaultBranch: "main", DefaultPermissionMode: "folder_jail",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if err := q.CreateForceRun(ctx, &db.ForceRun{
		ID: "fr_roles", WorkspaceID: wsID, Title: "roles", Goal: "roles", Status: "completed",
	}); err != nil {
		t.Fatalf("CreateForceRun: %v", err)
	}
	if err := q.CreateSession(ctx, &db.Session{
		ID: "sess_force_coord", WorkspaceID: &wsID, ForceRunID: strPtrService("fr_roles"),
		Kind: "force", ModelID: "exec", Mode: "force",
		CreatedAt: now, UpdatedAt: now, LastActivityAt: now,
	}); err != nil {
		t.Fatalf("CreateSession force: %v", err)
	}
	parts := `[{"type":"data-model-roles","data":{"memory":{"provider_id":"prov_mem","model_id":"mem-model"}}}]`
	if err := q.InsertMessage(ctx, &db.Message{
		ID: "msg_roles", SessionID: "sess_force_coord", Role: "assistant", Content: "",
		PartsJSON: &parts, CreatedAt: now,
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	forceRoles := svc.reportModelRoles(ctx, &ReportDTO{SessionID: "sess_force_coord", Kind: ReportKindForce})
	if forceRoles == nil || forceRoles.Memory == nil || forceRoles.Memory.ModelID != "mem-model" {
		t.Fatalf("force roles = %+v", forceRoles)
	}
}
