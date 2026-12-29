package app_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-spacemate/internal/apptest"
	"github.com/aurimasniekis/go-spacemate/internal/settings"
)

func TestFileSettings(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	const path = "/api/v1/settings/files"
	var v settings.FilesValues
	admin.Want(http.StatusOK, "GET", path, nil, &v)
	if want := (settings.FilesValues{FileMB: 20, TotalMB: 1024, MessageFiles: 10, TaskFiles: 20, PersonDailyMB: 200}); v != want {
		t.Errorf("at first %+v, want %+v", v, want)
	}
	v.FileMB = settings.MaxFileMB
	admin.Put(http.StatusOK, path, v, nil)
	v.FileMB++
	admin.Put(http.StatusUnprocessableEntity, path, v, nil)
	var keep settings.RetentionValues
	if admin.Want(http.StatusOK, "GET", "/api/v1/settings/retention", nil, &keep); keep.TaskFileDays != 90 {
		t.Errorf("files of closed tasks are kept %d days", keep.TaskFileDays)
	}
	admin.Want(http.StatusCreated, "POST", "/api/v1/users", map[string]any{"username": "sarah", "roles": []string{"viewer"}, "password": apptest.AdminPassword}, nil)
	s.SignIn("sarah", apptest.AdminPassword).Want(http.StatusForbidden, "PUT", path, v, nil)

	// The same settings for Terraform.
	link := "/terralink/v1/links/" + s.Link().ID() + "/resources/settings/create"
	token := s.WithToken(admin.Token("terralink:manage", "settings:read", "settings:manage"))
	token.Want(http.StatusOK, "POST", link, map[string]any{"protocol": "1", "contract": s.Link().Contract(),
		"planned": map[string]any{"section": "files", "values": `{"file_mb":25}`}, "config": map[string]any{"section": "files", "values": `{"file_mb":25}`}}, nil)
	if admin.Want(http.StatusOK, "GET", path, nil, &v); v.FileMB != 25 || v.TotalMB != 1024 {
		t.Errorf("after Terraform %+v", v)
	}

	// What is stored is under Storage.
	if _, err := s.Files.Save(t.Context(), "sarah", "notes.txt", -1, strings.NewReader("notes")); err != nil {
		t.Fatal(err)
	}
	res := admin.Do(t.Context(), "GET", "/api/v1/storage", nil, nil)
	defer func() { _ = res.Body.Close() }()
	var b strings.Builder
	if _, err := io.Copy(&b, res.Body); err != nil || !strings.Contains(b.String(), `"Files"`) {
		t.Errorf("storage: %s, %v", b.String(), err)
	}
}
