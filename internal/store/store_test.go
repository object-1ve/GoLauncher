package store

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/object-1ve/GoLauncher/internal/model"
)

func openStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir
}

func tableNames(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.Query("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		t.Fatalf("sqlite_master: %v", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatalf("scan: %v", err)
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	sort.Strings(names)
	return names
}

func TestOpenCreatesTablesAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	want := []string{"categories", "favorites", "files", "folder_sizes", "settings"}
	got := tableNames(t, s)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tables = %v, want %v", got, want)
	}

	if err := s.SaveFiles([]model.FileInfo{{ID: "keep", Name: "keep", Path: `C:\keep.exe`}}); err != nil {
		t.Fatalf("SaveFiles: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	again, err := Open(dir)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer again.Close()
	if got := tableNames(t, again); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tables after reopen = %v, want %v", got, want)
	}
	files, err := again.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles: %v", err)
	}
	if len(files) != 1 || files[0].ID != "keep" {
		t.Fatalf("reopen lost data: %+v", files)
	}
}

func TestOpenMigratesLegacyFilesTable(t *testing.T) {
	dir := t.TempDir()
	raw, err := sql.Open("sqlite", filepath.Join(dir, dbFileName))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE files (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, path TEXT NOT NULL,
  size INTEGER, type TEXT, icon TEXT, UNIQUE(path))`); err != nil {
		t.Fatalf("legacy create: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO files (id, name, path, size, type, icon)
  VALUES ('legacy', 'a.exe', 'C:\a.exe', 42, 'exe', 'data:image/png;base64,AAA')`); err != nil {
		t.Fatalf("legacy insert: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("legacy close: %v", err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	cols, err := tableColumns(s.db, "files")
	if err != nil {
		t.Fatalf("tableColumns: %v", err)
	}
	for _, name := range []string{"args", "category", "open_count", "last_opened", "content",
		"display_name", "created_at", "modified_at", "notes", "is_pinned"} {
		if !cols[name] {
			t.Errorf("column %q missing after migration", name)
		}
	}

	files, err := s.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("LoadFiles len = %d, want 1", len(files))
	}
	legacy := files[0]
	if legacy.ID != "legacy" || legacy.Name != "a.exe" || legacy.Path != `C:\a.exe` {
		t.Fatalf("legacy row = %+v", legacy)
	}
	if legacy.DisplayName != "a.exe" {
		t.Errorf("display_name = %q, want %q", legacy.DisplayName, "a.exe")
	}
	if legacy.Size != 42 || legacy.Type != "exe" || legacy.Icon != "data:image/png;base64,AAA" {
		t.Errorf("legacy row lost data: %+v", legacy)
	}
	if legacy.OpenCount == nil || *legacy.OpenCount != 0 {
		t.Errorf("open_count = %v, want 0", legacy.OpenCount)
	}

	// The unique key must now include args: same path+category, different args.
	for _, id := range []string{"one", "two"} {
		args := "--" + id
		if _, err := s.db.Exec(`INSERT INTO files
  (id, name, display_name, path, size, type, icon, args, category, open_count, is_pinned)
  VALUES (?, 'a.exe', 'a.exe', 'C:\a.exe', 42, 'exe', '', ?, 'main', 0, 0)`, id, args); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	files, err = s.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles after args insert: %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("files len = %d, want 3 (args must be part of the unique key)", len(files))
	}

	legacy2, err := hasLegacyUniqueIndex(s.db, "files")
	if err != nil {
		t.Fatalf("hasLegacyUniqueIndex: %v", err)
	}
	if legacy2 {
		t.Error("legacy unique index still present after migration")
	}
}

func TestSaveFilesNormalizesAndLoadRoundTrips(t *testing.T) {
	s, _ := openStore(t)

	before := time.Now().UnixMilli()
	content := "console.log(1)"
	notes := "hello"
	args := "--flag"
	category := "work"
	lastOpened := int64(1700000000123)
	created := int64(1690000000000)
	modified := int64(1690000000500)
	pinned := true
	openCount := int64(7)

	in := []model.FileInfo{
		{ID: "blank", Name: "blank", Path: "   "},
		{ID: "defaults", Name: "d.exe", Path: "  C:\\d.exe  "},
		{
			ID: "full", Name: "full.txt", DisplayName: "full", Path: `C:\full.txt`,
			Size: 12, Type: "txt", Icon: "data:image/png;base64,BBB",
			Content: &content, Args: &args, Category: &category,
			OpenCount: &openCount, LastOpened: &lastOpened,
			CreatedAt: &created, ModifiedAt: &modified, Notes: &notes, IsPinned: &pinned,
		},
	}
	if err := s.SaveFiles(in); err != nil {
		t.Fatalf("SaveFiles: %v", err)
	}

	files, err := s.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("files len = %d, want 2 (empty path skipped)", len(files))
	}
	// ORDER BY open_count DESC puts "full" (7) first.
	if files[0].ID != "full" {
		t.Fatalf("first file = %q, want full (open_count DESC)", files[0].ID)
	}
	full := files[0]
	if full.Content == nil || *full.Content != content {
		t.Errorf("content = %v", full.Content)
	}
	if full.Args == nil || *full.Args != args {
		t.Errorf("args = %v", full.Args)
	}
	if full.Category == nil || *full.Category != category {
		t.Errorf("category = %v", full.Category)
	}
	if full.Notes == nil || *full.Notes != notes {
		t.Errorf("notes = %v", full.Notes)
	}
	if full.IsPinned == nil || !*full.IsPinned {
		t.Errorf("is_pinned = %v", full.IsPinned)
	}
	if full.LastOpened == nil || *full.LastOpened != lastOpened {
		t.Errorf("last_opened = %v", full.LastOpened)
	}
	if full.CreatedAt == nil || *full.CreatedAt != created {
		t.Errorf("created_at = %v", full.CreatedAt)
	}
	if full.ModifiedAt == nil || *full.ModifiedAt != modified {
		t.Errorf("modified_at = %v", full.ModifiedAt)
	}
	if full.OpenCount == nil || *full.OpenCount != openCount {
		t.Errorf("open_count = %v", full.OpenCount)
	}
	if full.DirSizeCalculated == nil || !*full.DirSizeCalculated {
		t.Errorf("dir_size_calculated = %v, want true for a non-directory", full.DirSizeCalculated)
	}
	if full.IsReparsePoint == nil || *full.IsReparsePoint {
		t.Errorf("is_reparse_point = %v, want false", full.IsReparsePoint)
	}

	d := files[1]
	if d.ID != "defaults" {
		t.Fatalf("second file = %q, want defaults", d.ID)
	}
	if d.Path != `C:\d.exe` {
		t.Errorf("path = %q, want trimmed", d.Path)
	}
	if d.Category == nil || *d.Category != "main" {
		t.Errorf("category = %v, want main", d.Category)
	}
	if d.Args != nil {
		t.Errorf("args = %v, want nil for empty string", d.Args)
	}
	if d.OpenCount == nil || *d.OpenCount != 0 {
		t.Errorf("open_count = %v, want 0", d.OpenCount)
	}
	if d.IsPinned == nil || *d.IsPinned {
		t.Errorf("is_pinned = %v, want false", d.IsPinned)
	}
	if d.CreatedAt == nil || *d.CreatedAt < before {
		t.Errorf("created_at = %v, want >= %d", d.CreatedAt, before)
	}
	if d.ModifiedAt == nil || *d.ModifiedAt != *d.CreatedAt {
		t.Errorf("modified_at = %v, want created_at %v", d.ModifiedAt, d.CreatedAt)
	}
	if d.LastOpened != nil || d.Content != nil || d.Notes != nil {
		t.Errorf("unexpected non-nil optionals: %+v", d)
	}
	if d.DirSizeCalculated == nil || !*d.DirSizeCalculated {
		t.Errorf("dir_size_calculated = %v, want true", d.DirSizeCalculated)
	}
}

func TestSaveFilesReplacesWholeSet(t *testing.T) {
	s, _ := openStore(t)

	if err := s.SaveFiles([]model.FileInfo{
		{ID: "a", Name: "a", Path: `C:\a`},
		{ID: "b", Name: "b", Path: `C:\b`},
	}); err != nil {
		t.Fatalf("first SaveFiles: %v", err)
	}
	if err := s.SaveFiles([]model.FileInfo{{ID: "c", Name: "c", Path: `C:\c`}}); err != nil {
		t.Fatalf("second SaveFiles: %v", err)
	}
	files, err := s.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles: %v", err)
	}
	if len(files) != 1 || files[0].ID != "c" {
		t.Fatalf("files = %+v, want only c", files)
	}
}

func TestSaveFilesRollsBackOnError(t *testing.T) {
	s, _ := openStore(t)
	if err := s.SaveFiles([]model.FileInfo{{ID: "a", Name: "a", Path: `C:\a`}}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// INSERT OR REPLACE absorbs key conflicts, so the failure comes from a
	// trigger instead: the second row must abort the whole transaction.
	if _, err := s.db.Exec(`CREATE TRIGGER boom BEFORE INSERT ON files WHEN NEW.id = 'boom'
  BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	err := s.SaveFiles([]model.FileInfo{
		{ID: "one", Name: "one", Path: `C:\one`},
		{ID: "boom", Name: "boom", Path: `C:\boom`},
	})
	if err == nil {
		t.Fatal("SaveFiles with a failing row succeeded, want error")
	}
	files, err := s.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles: %v", err)
	}
	if len(files) != 1 || files[0].ID != "a" {
		t.Fatalf("files = %+v, want the pre-existing set (DELETE must roll back)", files)
	}
}

func TestAddFavoriteIsIdempotent(t *testing.T) {
	s, _ := openStore(t)

	first, err := s.AddFavorite(`C:\a.exe`, "A")
	if err != nil {
		t.Fatalf("AddFavorite: %v", err)
	}
	second, err := s.AddFavorite(`C:\a.exe`, "Different name")
	if err != nil {
		t.Fatalf("second AddFavorite: %v", err)
	}
	if first.ID != second.ID {
		t.Errorf("ids differ: %d vs %d", first.ID, second.ID)
	}
	if first.SortOrder != second.SortOrder {
		t.Errorf("sort_order changed: %d vs %d", first.SortOrder, second.SortOrder)
	}
	if second.Name != "A" {
		t.Errorf("name = %q, want the existing row's name", second.Name)
	}
	favs, err := s.Favorites()
	if err != nil {
		t.Fatalf("Favorites: %v", err)
	}
	if len(favs) != 1 {
		t.Fatalf("favorites len = %d, want 1", len(favs))
	}
	if favs[0].ID != first.ID {
		t.Errorf("favorite id = %d, want %d", favs[0].ID, first.ID)
	}

	other, err := s.AddFavorite(`C:\b.exe`, "")
	if err != nil {
		t.Fatalf("AddFavorite b: %v", err)
	}
	if other.SortOrder != first.SortOrder+1 {
		t.Errorf("sort_order = %d, want %d", other.SortOrder, first.SortOrder+1)
	}
	if other.Name != "b.exe" {
		t.Errorf("name = %q, want the basename", other.Name)
	}
	if ok, err := s.IsFavorite(`C:\a.exe`); err != nil || !ok {
		t.Errorf("IsFavorite = %v, %v", ok, err)
	}
	if err := s.RemoveFavorite(`C:\a.exe`); err != nil {
		t.Fatalf("RemoveFavorite: %v", err)
	}
	if ok, err := s.IsFavorite(`C:\a.exe`); err != nil || ok {
		t.Errorf("IsFavorite after remove = %v, %v", ok, err)
	}
}

func TestAddFavoriteSeedsOpenCountAndIncrementBumpsBoth(t *testing.T) {
	s, _ := openStore(t)
	count := int64(4)
	if err := s.SaveFiles([]model.FileInfo{
		{ID: "a", Name: "a.exe", Path: `C:\a.exe`, OpenCount: &count},
	}); err != nil {
		t.Fatalf("SaveFiles: %v", err)
	}
	fav, err := s.AddFavorite(`C:\a.exe`, "a")
	if err != nil {
		t.Fatalf("AddFavorite: %v", err)
	}
	if fav.OpenCount != 4 {
		t.Fatalf("favorite open_count = %d, want 4 (seeded from files)", fav.OpenCount)
	}

	if err := s.IncrementOpenCount(`C:\a.exe`); err != nil {
		t.Fatalf("IncrementOpenCount: %v", err)
	}
	files, err := s.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles: %v", err)
	}
	if len(files) != 1 || files[0].OpenCount == nil || *files[0].OpenCount != 5 {
		t.Fatalf("files open_count = %+v, want 5", files)
	}
	if files[0].LastOpened == nil {
		t.Error("last_opened not set on files row")
	}
	favs, err := s.Favorites()
	if err != nil {
		t.Fatalf("Favorites: %v", err)
	}
	if len(favs) != 1 || favs[0].OpenCount != 5 {
		t.Fatalf("favorites = %+v, want open_count 5", favs)
	}

	if err := s.IncrementOpenCount(`C:\missing.exe`); err != nil {
		t.Errorf("IncrementOpenCount on unknown path = %v, want nil", err)
	}
}

func TestDeleteCategoryRemovesOnlyItsFiles(t *testing.T) {
	s, _ := openStore(t)
	if err := s.SaveCategories([]model.Category{
		{ID: "work", Name: "Work", SortOrder: 1},
		{ID: "play", Name: "Play", SortOrder: 0},
	}); err != nil {
		t.Fatalf("SaveCategories: %v", err)
	}
	work, play := "work", "play"
	if err := s.SaveFiles([]model.FileInfo{
		{ID: "w1", Name: "w1", Path: `C:\w1`, Category: &work},
		{ID: "p1", Name: "p1", Path: `C:\p1`, Category: &play},
	}); err != nil {
		t.Fatalf("SaveFiles: %v", err)
	}
	if err := s.RenameCategory("work", "Work 2"); err != nil {
		t.Fatalf("RenameCategory: %v", err)
	}
	cats, err := s.LoadCategories()
	if err != nil {
		t.Fatalf("LoadCategories: %v", err)
	}
	if len(cats) != 2 || cats[0].ID != "play" || cats[1].ID != "work" || cats[1].Name != "Work 2" {
		t.Fatalf("categories = %+v, want sort_order ASC with the rename applied", cats)
	}

	if err := s.DeleteCategory("work"); err != nil {
		t.Fatalf("DeleteCategory: %v", err)
	}
	cats, err = s.LoadCategories()
	if err != nil {
		t.Fatalf("LoadCategories: %v", err)
	}
	if len(cats) != 1 || cats[0].ID != "play" {
		t.Fatalf("categories = %+v, want only play", cats)
	}
	files, err := s.LoadFiles()
	if err != nil {
		t.Fatalf("LoadFiles: %v", err)
	}
	if len(files) != 1 || files[0].ID != "p1" {
		t.Fatalf("files = %+v, want only p1", files)
	}
}

func TestLauncherStateDefaultsSnakeCaseAndSanitize(t *testing.T) {
	s, dir := openStore(t)

	if st := s.LoadLauncherState(); st != model.DefaultLauncherState() {
		t.Fatalf("defaults = %+v, want %+v", st, model.DefaultLauncherState())
	}

	snake := `{"current_category":"work","sort_method":"name","sort_order":"asc",
"classify_method":"letter","explorer_path":"C:\\"}`
	if err := os.WriteFile(filepath.Join(dir, launcherStateFileName), []byte(snake), 0o644); err != nil {
		t.Fatalf("write snake_case: %v", err)
	}
	st := s.LoadLauncherState()
	if st.CurrentCategory != "work" || st.SortMethod != "name" || st.SortOrder != "asc" ||
		st.ClassifyMethod != "letter" || st.ExplorerPath == nil || *st.ExplorerPath != `C:\` {
		t.Fatalf("snake_case read = %+v", st)
	}

	bad := `{"currentCategory":"  ","sortMethod":"bogus","sortOrder":"sideways","classifyMethod":"nope"}`
	if err := os.WriteFile(filepath.Join(dir, launcherStateFileName), []byte(bad), 0o644); err != nil {
		t.Fatalf("write bad: %v", err)
	}
	st = s.LoadLauncherState()
	if st.CurrentCategory != "all_files" || st.SortMethod != "openCount" ||
		st.SortOrder != "desc" || st.ClassifyMethod != "none" {
		t.Fatalf("sanitized = %+v", st)
	}

	broken := `{not json`
	if err := os.WriteFile(filepath.Join(dir, launcherStateFileName), []byte(broken), 0o644); err != nil {
		t.Fatalf("write broken: %v", err)
	}
	if st := s.LoadLauncherState(); st != model.DefaultLauncherState() {
		t.Fatalf("broken file = %+v, want defaults", st)
	}
}

func TestLauncherStateFallsBackToSettingsTable(t *testing.T) {
	s, dir := openStore(t)
	if _, err := s.db.Exec(
		"INSERT OR REPLACE INTO settings (key, value) VALUES ('launcher_state', ?)",
		`{"currentCategory":"from_db","sortMethod":"created_at","sortOrder":"asc","classifyMethod":"type"}`); err != nil {
		t.Fatalf("insert settings: %v", err)
	}
	st := s.LoadLauncherState()
	if st.CurrentCategory != "from_db" || st.SortMethod != "created_at" || st.ClassifyMethod != "type" {
		t.Fatalf("settings fallback = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, launcherStateFileName)); err == nil {
		t.Error("LoadLauncherState must not create launcher_state.json")
	}
}

func TestSaveLauncherStateRoundTripsCamelCase(t *testing.T) {
	s, dir := openStore(t)
	explorer := `D:\projects`
	want := model.LauncherState{
		CurrentCategory: "work", SortMethod: "name", SortOrder: "asc",
		ClassifyMethod: "type", ExplorerPath: &explorer,
	}
	if err := s.SaveLauncherState(want); err != nil {
		t.Fatalf("SaveLauncherState: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, launcherStateFileName))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(data, &onDisk); err != nil {
		t.Fatalf("json: %v", err)
	}
	for _, key := range []string{"currentCategory", "sortMethod", "sortOrder", "classifyMethod", "explorerPath"} {
		if _, ok := onDisk[key]; !ok {
			t.Errorf("on-disk JSON missing camelCase key %q: %s", key, data)
		}
	}
	if _, ok := onDisk["current_category"]; ok {
		t.Errorf("on-disk JSON wrote snake_case: %s", data)
	}
	if !strings.Contains(string(data), "\n  ") {
		t.Errorf("launcher_state.json is not pretty-printed: %s", data)
	}
	if got := s.LoadLauncherState(); got.CurrentCategory != want.CurrentCategory ||
		got.SortMethod != want.SortMethod || got.SortOrder != want.SortOrder ||
		got.ClassifyMethod != want.ClassifyMethod ||
		got.ExplorerPath == nil || *got.ExplorerPath != explorer {
		t.Fatalf("round-trip = %+v, want %+v", got, want)
	}

	// Sanitize on write: out-of-range values must not reach disk.
	if err := s.SaveLauncherState(model.LauncherState{SortMethod: "bogus", SortOrder: "x"}); err != nil {
		t.Fatalf("SaveLauncherState: %v", err)
	}
	got := s.LoadLauncherState()
	if got.CurrentCategory != "all_files" || got.SortMethod != "openCount" ||
		got.SortOrder != "desc" || got.ClassifyMethod != "none" {
		t.Fatalf("sanitized round-trip = %+v", got)
	}
}

func TestSettingsAbsentRoundTripAndMalformed(t *testing.T) {
	s, dir := openStore(t)

	if st, err := s.LoadSettings(); st != nil || err != nil {
		t.Fatalf("absent LoadSettings = (%v, %v), want (nil, nil)", st, err)
	}

	want := model.DefaultSettings()
	want.General.AutoStart = true
	want.General.RecentCount = 999
	want.Appearance.Transparency = 0.05
	want.Appearance.IconSize = 4
	want.Appearance.SidebarWidth = 0
	want.Shortcuts.ShowHide = "Ctrl+Space"
	if err := s.SaveSettings(&want); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, settingsFileName))
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	if !strings.Contains(string(data), "\n  ") || !strings.Contains(string(data), `"autoStart"`) {
		t.Errorf("settings.json not pretty camelCase: %s", data)
	}
	got, err := s.LoadSettings()
	if err != nil || got == nil {
		t.Fatalf("LoadSettings = (%v, %v)", got, err)
	}
	if !got.General.AutoStart || got.Shortcuts.ShowHide != "Ctrl+Space" {
		t.Errorf("round-trip lost values: %+v", got)
	}
	if got.General.RecentCount != 50 {
		t.Errorf("recentCount = %d, want clamped to 50", got.General.RecentCount)
	}
	if got.Appearance.Transparency != 0.1 {
		t.Errorf("transparency = %v, want clamped to 0.1", got.Appearance.Transparency)
	}
	if got.Appearance.IconSize != 16 {
		t.Errorf("iconSize = %d, want clamped to 16", got.Appearance.IconSize)
	}
	if got.Appearance.SidebarWidth != 150 {
		t.Errorf("sidebarWidth = %d, want defaulted to 150", got.Appearance.SidebarWidth)
	}

	if err := os.WriteFile(filepath.Join(dir, settingsFileName), []byte("{oops"), 0o644); err != nil {
		t.Fatalf("write malformed: %v", err)
	}
	if st, err := s.LoadSettings(); err == nil || st != nil {
		t.Fatalf("malformed LoadSettings = (%v, %v), want an error", st, err)
	}
}

func TestFolderSizesRoundTrip(t *testing.T) {
	s, _ := openStore(t)

	sizes, err := s.FolderSizes()
	if err != nil {
		t.Fatalf("FolderSizes: %v", err)
	}
	if len(sizes) != 0 {
		t.Fatalf("initial sizes = %v, want empty", sizes)
	}
	if err := s.SetFolderSize(`C:\one`, 1024); err != nil {
		t.Fatalf("SetFolderSize: %v", err)
	}
	if err := s.SetFolderSize(`C:\two`, 2048); err != nil {
		t.Fatalf("SetFolderSize: %v", err)
	}
	if err := s.SetFolderSize(`C:\one`, 4096); err != nil {
		t.Fatalf("SetFolderSize replace: %v", err)
	}
	sizes, err = s.FolderSizes()
	if err != nil {
		t.Fatalf("FolderSizes: %v", err)
	}
	if len(sizes) != 2 || sizes[`C:\one`] != 4096 || sizes[`C:\two`] != 2048 {
		t.Fatalf("sizes = %v", sizes)
	}

	var lastUpdated int64
	if err := s.db.QueryRow("SELECT last_updated FROM folder_sizes WHERE path = ?", `C:\one`).Scan(&lastUpdated); err != nil {
		t.Fatalf("last_updated: %v", err)
	}
	if delta := time.Now().Unix() - lastUpdated; delta < -2 || delta > 60 {
		t.Errorf("last_updated = %d, want unix seconds near now", lastUpdated)
	}
}
