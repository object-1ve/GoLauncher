package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/object-1ve/GoLauncher/internal/model"
)

func TestImportOopsLauncherMergesAndIsIdempotent(t *testing.T) {
	legacyPath := filepath.Join(t.TempDir(), "oopslauncher.db")
	legacy, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatalf("sql.Open legacy: %v", err)
	}
	for _, ddl := range []string{
		`CREATE TABLE categories (
		  id TEXT PRIMARY KEY, name TEXT NOT NULL, sort_order INTEGER DEFAULT 0,
		  parent_id TEXT, icon TEXT)`,
		`CREATE TABLE files (
		  id TEXT PRIMARY KEY, name TEXT NOT NULL, display_name TEXT NOT NULL,
		  path TEXT NOT NULL, size INTEGER, type TEXT, icon TEXT, content TEXT,
		  args TEXT NOT NULL DEFAULT '', category TEXT NOT NULL DEFAULT 'main',
		  open_count INTEGER DEFAULT 0, last_opened INTEGER, created_at INTEGER,
		  modified_at INTEGER, notes TEXT, is_pinned INTEGER DEFAULT 0,
		  UNIQUE(category, path, args))`,
	} {
		if _, err := legacy.Exec(ddl); err != nil {
			t.Fatalf("legacy ddl: %v", err)
		}
	}
	for _, q := range []string{
		`INSERT INTO categories (id, name, sort_order, parent_id) VALUES
		  ('old-tools', '工具', 0, NULL),
		  ('old-common', '常用', 1, NULL),
		  ('old-nested', '子类', 2, 'old-tools')`,
		`INSERT INTO files (id, name, display_name, path, type, category, args, content, is_pinned, open_count) VALUES
		  ('f1', 'a.exe', 'a', 'C:\\a.exe', 'exe', 'old-tools', '', NULL, 1, 3),
		  ('f2', 'b.txt', 'b', 'C:\\b.txt', 'txt', 'old-common', '', 'hello', 0, 0),
		  ('f3', 'c.exe', 'c', 'C:\\c.exe', 'exe', 'old-nested', '', NULL, 0, 0),
		  ('f4', 'main.lnk', 'main', 'C:\\main.lnk', 'lnk', 'main', '', NULL, 0, 0),
		  ('f5', 'start.lnk', 'start', 'C:\\start.lnk', 'lnk', 'start_menu', '', NULL, 0, 0)`,
	} {
		if _, err := legacy.Exec(q); err != nil {
			t.Fatalf("legacy insert: %v", err)
		}
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("legacy close: %v", err)
	}

	s, _ := openStore(t)
	if err := s.SaveCategories([]model.Category{{ID: "existing-tools", Name: "工具", SortOrder: 0}}); err != nil {
		t.Fatalf("SaveCategories: %v", err)
	}

	first, err := s.ImportOopsLauncher(legacyPath)
	if err != nil {
		t.Fatalf("ImportOopsLauncher: %v", err)
	}
	if first.Categories != 3 || first.Files != 4 {
		t.Errorf("first import = %+v, want 3 categories and 4 files", first)
	}

	cats, err := s.LoadCategories()
	if err != nil {
		t.Fatalf("LoadCategories: %v", err)
	}
	byID := map[string]model.Category{}
	for _, c := range cats {
		byID[c.ID] = c
	}
	if _, ok := byID["old-common"]; !ok {
		t.Error("old-common category was not imported")
	}
	if tools, ok := byID["existing-tools"]; !ok || tools.Name != "工具" {
		t.Errorf("existing category lost: %+v", tools)
	}
	if nested, ok := byID["old-nested"]; !ok {
		t.Error("nested category was not imported")
	} else if nested.ParentID == nil || *nested.ParentID != "existing-tools" {
		t.Errorf("nested parent = %v, want the existing 工具 category", nested.ParentID)
	}

	files, err := s.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles: %v", err)
	}
	byFile := map[string]model.FileInfo{}
	for _, f := range files {
		byFile[f.ID] = f
	}
	if len(files) != 4 {
		t.Fatalf("files = %d, want 4 (start_menu excluded)", len(files))
	}
	if f := byFile["f1"]; f.Category == nil || *f.Category != "existing-tools" {
		t.Errorf("f1 category = %v, want existing-tools", f.Category)
	}
	if f := byFile["f2"]; f.Content == nil || *f.Content != "hello" {
		t.Errorf("f2 content = %v, want hello", f.Content)
	}
	if f := byFile["f3"]; f.Category == nil || *f.Category != "old-nested" {
		t.Errorf("f3 category = %v, want old-nested", f.Category)
	}
	if f := byFile["f4"]; f.Category == nil || *f.Category != "main" {
		t.Errorf("f4 category = %v, want main", f.Category)
	}
	if _, ok := byFile["f5"]; ok {
		t.Error("start_menu file was imported")
	}

	second, err := s.ImportOopsLauncher(legacyPath)
	if err != nil {
		t.Fatalf("second ImportOopsLauncher: %v", err)
	}
	if second.Categories != 0 || second.Files != 0 {
		t.Errorf("second import = %+v, want no new data", second)
	}
}
