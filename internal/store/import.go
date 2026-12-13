package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ImportResult reports what a migration added. Existing categories and files
// are reused or skipped, so a second import reports zero.
type ImportResult struct {
	Categories int
	Files      int
}

// OopsLauncherDBPath returns the default data directory of the Tauri build:
// %APPDATA%\com.oopslauncher.app on Windows. The old app has no export UI, so
// its SQLite database is read directly.
func OopsLauncherDBPath() (string, bool) {
	var candidates []string
	if dir, err := os.UserConfigDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(dir, "com.oopslauncher.app", dbFileName),
			filepath.Join(dir, "OopsLauncher", dbFileName),
		)
	}
	if runtime.GOOS == "linux" {
		// Tauri's app_data_dir on Linux is XDG_DATA_HOME, not XDG_CONFIG_HOME.
		dir := os.Getenv("XDG_DATA_HOME")
		if dir == "" {
			if home, err := os.UserHomeDir(); err == nil {
				dir = filepath.Join(home, ".local", "share")
			}
		}
		if dir != "" {
			candidates = append(candidates, filepath.Join(dir, "com.oopslauncher.app", dbFileName))
		}
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, true
		}
	}
	return "", false
}

type legacyCategory struct {
	id        string
	name      string
	parentID  sql.NullString
	icon      sql.NullString
	sortOrder int64
}

type categoryInsert struct {
	newID    string
	name     string
	parentID sql.NullString
	icon     sql.NullString
	order    int32
}

// ImportOopsLauncher copies the user categories and their files from the old
// app's database, without touching the old file. Categories are matched by id,
// then by name; files are matched by (category, path, args), so importing
// again only fills in what is missing. The special start_menu bucket is left
// for RefreshStartMenu to rebuild.
func (s *Store) ImportOopsLauncher(source string) (ImportResult, error) {
	var result ImportResult

	source = strings.TrimSpace(source)
	if source == "" {
		return result, errors.New("OopsLauncher 数据库路径为空")
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		return result, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return result, fmt.Errorf("找不到 OopsLauncher 数据库: %w", err)
	}
	if !info.Mode().IsRegular() {
		return result, errors.New("OopsLauncher 数据库路径不是文件")
	}
	current, _ := filepath.Abs(filepath.Join(s.dir, dbFileName))
	if current != "" && strings.EqualFold(abs, current) {
		return result, errors.New("不能从 GoLauncher 当前数据库导入")
	}

	if _, err := s.db.Exec("ATTACH DATABASE ? AS legacy", abs); err != nil {
		return result, fmt.Errorf("打开 OopsLauncher 数据库失败: %w", err)
	}
	defer func() { _, _ = s.db.Exec("DETACH DATABASE legacy") }()

	categories, err := s.legacyCategories()
	if err != nil {
		return result, err
	}
	existing, err := s.LoadCategories()
	if err != nil {
		return result, err
	}

	mapping := make(map[string]string, len(categories))
	byID := make(map[string]bool, len(existing))
	byName := make(map[string]string, len(existing))
	maxOrder := int32(-1)
	for _, c := range existing {
		byID[c.ID] = true
		byName[normalizeCategoryName(c.Name)] = c.ID
		maxOrder = max(maxOrder, c.SortOrder)
	}
	offset := maxOrder + 1
	var inserts []categoryInsert

	for _, c := range categories {
		if c.id == "" || strings.TrimSpace(c.name) == "" {
			continue
		}
		if byID[c.id] {
			mapping[c.id] = c.id
			continue
		}
		if id, ok := byName[normalizeCategoryName(c.name)]; ok {
			mapping[c.id] = id
			continue
		}
		inserts = append(inserts, categoryInsert{
			newID:    c.id,
			name:     c.name,
			parentID: c.parentID,
			icon:     c.icon,
			order:    offset + int32(c.sortOrder),
		})
		mapping[c.id] = c.id
		byID[c.id] = true
		byName[normalizeCategoryName(c.name)] = c.id
	}

	// Very old databases can hold files whose category row is missing; the
	// old app would have shown them under "main". Keep those files rather than
	// dropping them silently.
	orphanCategories, err := s.legacyOrphanFileCategories()
	if err != nil {
		return result, err
	}
	for i, category := range orphanCategories {
		if _, ok := mapping[category]; ok {
			continue
		}
		if byID[category] {
			mapping[category] = category
			continue
		}
		if id, ok := byName[normalizeCategoryName(category)]; ok {
			mapping[category] = id
			continue
		}
		newID := category
		if newID == "" {
			newID = fmt.Sprintf("%d-orphan-%d", time.Now().UnixNano(), i)
		}
		inserts = append(inserts, categoryInsert{
			newID: newID,
			name:  category,
			order: offset + int32(len(categories)+i),
		})
		mapping[category] = newID
		byID[newID] = true
		byName[normalizeCategoryName(category)] = newID
	}

	tx, err := s.db.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	for _, c := range inserts {
		if _, err := tx.Exec(
			"INSERT INTO categories (id, parent_id, name, icon, sort_order) VALUES (?, ?, ?, ?, ?)",
			c.newID, c.parentID, c.name, c.icon, c.order); err != nil {
			return result, fmt.Errorf("导入分类 %q 失败: %w", c.name, err)
		}
		result.Categories++
	}
	// Parent ids are only known after every category has a mapping.
	for _, c := range inserts {
		if !c.parentID.Valid {
			continue
		}
		parent, ok := mapping[c.parentID.String]
		if !ok {
			continue
		}
		if _, err := tx.Exec("UPDATE categories SET parent_id = ? WHERE id = ?", parent, c.newID); err != nil {
			return result, err
		}
	}

	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO files (
    id, name, display_name, path, size, type, icon, content, args, category, open_count,
    last_opened, created_at, modified_at, notes, is_pinned)
  SELECT id, name, display_name, path, size, type, icon, content, args, ?, open_count,
    last_opened, created_at, modified_at, notes, is_pinned
  FROM legacy.files
  WHERE category = ? AND trim(path) <> ''`)
	if err != nil {
		return result, err
	}
	for oldCategory, newCategory := range mapping {
		if oldCategory == "start_menu" {
			continue
		}
		res, err := stmt.Exec(newCategory, oldCategory)
		if err != nil {
			stmt.Close()
			return result, fmt.Errorf("导入分类文件失败: %w", err)
		}
		n, _ := res.RowsAffected()
		result.Files += int(n)
	}
	if err := stmt.Close(); err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

func normalizeCategoryName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func (s *Store) legacyCategories() ([]legacyCategory, error) {
	rows, err := s.db.Query(`SELECT id, name, parent_id, icon, sort_order
  FROM legacy.categories ORDER BY sort_order ASC, name ASC`)
	if err != nil {
		return nil, fmt.Errorf("读取 OopsLauncher 分类失败（数据库结构不兼容）: %w", err)
	}
	defer rows.Close()

	var categories []legacyCategory
	for rows.Next() {
		var c legacyCategory
		var sortOrder sql.NullInt64
		if err := rows.Scan(&c.id, &c.name, &c.parentID, &c.icon, &sortOrder); err != nil {
			return nil, err
		}
		c.sortOrder = sortOrder.Int64
		categories = append(categories, c)
	}
	return categories, rows.Err()
}

func (s *Store) legacyOrphanFileCategories() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT category FROM legacy.files
  WHERE category <> '' AND category NOT IN ('start_menu', 'all_files', 'file_explorer')
    AND category NOT IN (SELECT id FROM legacy.categories)`)
	if err != nil {
		return nil, fmt.Errorf("读取 OopsLauncher 文件分类失败: %w", err)
	}
	defer rows.Close()

	var categories []string
	for rows.Next() {
		var category string
		if err := rows.Scan(&category); err != nil {
			return nil, err
		}
		categories = append(categories, category)
	}
	return categories, rows.Err()
}
