package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/object-1ve/GoLauncher/internal/model"

	_ "modernc.org/sqlite"
)

const (
	dbFileName            = model.DatabaseFileName
	launcherStateFileName = model.LauncherStateFileName
	settingsFileName      = model.SettingsFileName
)

// Store is the SQLite + JSON persistence layer for one data directory.
type Store struct {
	db  *sql.DB
	dir string
}

// queryer is satisfied by both *sql.DB and *sql.Tx.
type queryer interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
}

// Open opens (creating if needed) dir/oopslauncher.db, runs migrations, and
// uses dir for launcher_state.json and settings.json.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, dbFileName))
	if err != nil {
		return nil, err
	}
	// One connection keeps the per-connection pragmas below in force for the
	// store's lifetime and avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	s := &Store{db: db, dir: dir}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

const filesCreateSQL = `CREATE TABLE IF NOT EXISTS files (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, display_name TEXT NOT NULL, path TEXT NOT NULL,
  size INTEGER, type TEXT, icon TEXT, content TEXT, args TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL DEFAULT 'main', open_count INTEGER DEFAULT 0, last_opened INTEGER,
  created_at INTEGER, modified_at INTEGER, notes TEXT, is_pinned INTEGER DEFAULT 0,
  UNIQUE(category, path, args))`

const filesCreateNoIfSQL = `CREATE TABLE files (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, display_name TEXT NOT NULL, path TEXT NOT NULL,
  size INTEGER, type TEXT, icon TEXT, content TEXT, args TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL DEFAULT 'main', open_count INTEGER DEFAULT 0, last_opened INTEGER,
  created_at INTEGER, modified_at INTEGER, notes TEXT, is_pinned INTEGER DEFAULT 0,
  UNIQUE(category, path, args))`

var createStatements = []string{
	`CREATE TABLE IF NOT EXISTS folder_sizes (path TEXT PRIMARY KEY, size INTEGER NOT NULL, last_updated INTEGER NOT NULL)`,
	filesCreateSQL,
	`CREATE TABLE IF NOT EXISTS categories (
  id TEXT PRIMARY KEY, parent_id TEXT, name TEXT NOT NULL, icon TEXT, sort_order INTEGER NOT NULL DEFAULT 0)`,
	`CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS favorites (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, path TEXT NOT NULL UNIQUE,
  sort_order INTEGER NOT NULL DEFAULT 0, open_count INTEGER NOT NULL DEFAULT 0, last_opened INTEGER)`,
}

type columnMigration struct {
	name string
	def  string
}

// Order matters: an older database gains columns in this order.
var filesColumnMigrations = []columnMigration{
	{"category", "TEXT NOT NULL DEFAULT 'main'"},
	{"open_count", "INTEGER DEFAULT 0"},
	{"last_opened", "INTEGER"},
	{"content", "TEXT"},
	{"args", "TEXT NOT NULL DEFAULT ''"},
	{"display_name", "TEXT"},
	{"created_at", "INTEGER"},
	{"modified_at", "INTEGER"},
	{"notes", "TEXT"},
	{"is_pinned", "INTEGER DEFAULT 0"},
}

var categoriesColumnMigrations = []columnMigration{
	{"parent_id", "TEXT"},
	{"icon", "TEXT"},
	{"sort_order", "INTEGER NOT NULL DEFAULT 0"},
}

var favoritesColumnMigrations = []columnMigration{
	{"open_count", "INTEGER NOT NULL DEFAULT 0"},
	{"last_opened", "INTEGER"},
}

func (s *Store) migrate() error {
	if _, err := s.db.Exec("PRAGMA journal_mode = WAL"); err != nil {
		return err
	}
	if _, err := s.db.Exec("PRAGMA synchronous = NORMAL"); err != nil {
		return err
	}
	for _, ddl := range createStatements {
		if _, err := s.db.Exec(ddl); err != nil {
			return err
		}
	}
	if err := migrateFiles(s.db); err != nil {
		return err
	}
	if err := addMissingColumns(s.db, "categories", categoriesColumnMigrations); err != nil {
		return err
	}
	if err := addMissingColumns(s.db, "favorites", favoritesColumnMigrations); err != nil {
		return err
	}
	return nil
}

func migrateFiles(db *sql.DB) error {
	if err := addMissingColumns(db, "files", filesColumnMigrations); err != nil {
		return err
	}
	if _, err := db.Exec("UPDATE files SET display_name = name WHERE display_name IS NULL OR display_name = ''"); err != nil {
		return err
	}
	legacy, err := hasLegacyUniqueIndex(db, "files")
	if err != nil {
		return err
	}
	if !legacy {
		return nil
	}
	return rebuildFilesTable(db)
}

func addMissingColumns(q queryer, table string, migrations []columnMigration) error {
	cols, err := tableColumns(q, table)
	if err != nil {
		return err
	}
	for _, m := range migrations {
		if cols[m.name] {
			continue
		}
		if _, err := q.Exec("ALTER TABLE " + table + " ADD COLUMN " + m.name + " " + m.def); err != nil {
			return err
		}
	}
	return nil
}

func tableColumns(q queryer, table string) (map[string]bool, error) {
	rows, err := q.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   sql.NullString
			notnull sql.NullInt64
			dflt    sql.NullString
			pk      sql.NullInt64
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

// hasLegacyUniqueIndex reports whether table carries a UNIQUE index on exactly
// (path) or (category,path) — the old constraint that made one exe with
// different shortcut arguments a duplicate.
func hasLegacyUniqueIndex(q queryer, table string) (bool, error) {
	indexes, err := pragmaRows(q, "PRAGMA index_list("+table+")")
	if err != nil {
		return false, err
	}
	for _, row := range indexes {
		if len(row) < 3 {
			continue
		}
		name := row[1]
		unique, err := strconv.ParseBool(row[2])
		if err != nil || !unique {
			continue
		}
		quoted := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
		info, err := pragmaRows(q, "PRAGMA index_info("+quoted+")")
		if err != nil {
			return false, err
		}
		set := map[string]bool{}
		for _, col := range info {
			if len(col) < 3 || col[2] == "" {
				// Expression index: cannot be the legacy constraint.
				set["\x00expression"] = true
				continue
			}
			set[col[2]] = true
		}
		if isColumnSet(set, "path") || isColumnSet(set, "category", "path") {
			return true, nil
		}
	}
	return false, nil
}

func isColumnSet(set map[string]bool, names ...string) bool {
	if len(set) != len(names) {
		return false
	}
	for _, n := range names {
		if !set[n] {
			return false
		}
	}
	return true
}

// pragmaRows returns every row of a pragma as strings, so column-count changes
// between SQLite versions do not break scanning.
func pragmaRows(q queryer, stmt string) ([][]string, error) {
	rows, err := q.Query(stmt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out [][]string
	for rows.Next() {
		raw := make([]sql.RawBytes, len(cols))
		dest := make([]any, len(cols))
		for i := range raw {
			dest[i] = &raw[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		vals := make([]string, len(cols))
		for i, b := range raw {
			vals[i] = string(b)
		}
		out = append(out, vals)
	}
	return out, rows.Err()
}

// rebuildFilesTable recreates files with the (category,path,args) unique key.
// last_opened is deliberately dropped; open counts and the rest survive.
func rebuildFilesTable(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmts := []string{
		"ALTER TABLE files RENAME TO files_old",
		filesCreateNoIfSQL,
		`INSERT OR IGNORE INTO files (
    id, name, display_name, path, size, type, icon, content, args, category, open_count,
    created_at, modified_at, notes, is_pinned)
  SELECT
    id, name, COALESCE(NULLIF(display_name, ''), name), path, size, COALESCE(type, ''),
    COALESCE(icon, ''), content, COALESCE(args, ''), COALESCE(category, 'main'),
    COALESCE(open_count, 0), created_at, created_at, notes, 0
  FROM files_old`,
		"DROP TABLE files_old",
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nowMillis() int64 { return time.Now().UnixMilli() }

func nowSeconds() int64 { return time.Now().Unix() }

// SaveFiles replaces the whole files table with files in one transaction.
func (s *Store) SaveFiles(files []model.FileInfo) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM files"); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT OR REPLACE INTO files (
    id, name, display_name, path, size, type, icon, content, args, category, open_count,
    last_opened, created_at, modified_at, notes, is_pinned)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := nowMillis()
	for _, f := range files {
		path := strings.TrimSpace(f.Path)
		if path == "" {
			continue
		}
		category := "main"
		if f.Category != nil && *f.Category != "" {
			category = *f.Category
		}
		createdAt := now
		if f.CreatedAt != nil {
			createdAt = *f.CreatedAt
		}
		modifiedAt := createdAt
		if f.ModifiedAt != nil {
			modifiedAt = *f.ModifiedAt
		}
		args := ""
		if f.Args != nil {
			args = *f.Args
		}
		openCount := int64(0)
		if f.OpenCount != nil {
			openCount = *f.OpenCount
		}
		pinned := 0
		if f.IsPinned != nil && *f.IsPinned {
			pinned = 1
		}
		if _, err := stmt.Exec(f.ID, f.Name, f.DisplayName, path, f.Size, f.Type, f.Icon,
			f.Content, args, category, openCount, f.LastOpened, createdAt, modifiedAt,
			f.Notes, pinned); err != nil {
			return fmt.Errorf("Failed to save file %s: %w", f.Name, err)
		}
	}
	if err := stmt.Close(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Fold the WAL back into the main database file so it stays self-contained.
	_, _ = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return nil
}

func (s *Store) LoadFiles() ([]model.FileInfo, error) {
	rows, err := s.db.Query(`SELECT id, name, display_name, path, size, type, icon, content, args,
    category, open_count, last_opened, created_at, modified_at, notes, is_pinned
  FROM files ORDER BY open_count DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	files := []model.FileInfo{}
	for rows.Next() {
		var (
			f          model.FileInfo
			display    sql.NullString
			size       sql.NullInt64
			fileType   sql.NullString
			icon       sql.NullString
			content    sql.NullString
			args       sql.NullString
			category   sql.NullString
			openCount  sql.NullInt64
			lastOpened sql.NullInt64
			createdAt  sql.NullInt64
			modifiedAt sql.NullInt64
			notes      sql.NullString
			pinned     sql.NullInt64
		)
		if err := rows.Scan(&f.ID, &f.Name, &display, &f.Path, &size, &fileType, &icon,
			&content, &args, &category, &openCount, &lastOpened, &createdAt, &modifiedAt,
			&notes, &pinned); err != nil {
			return nil, err
		}
		f.DisplayName = display.String
		f.Size = size.Int64
		f.Type = fileType.String
		f.Icon = icon.String
		if content.Valid {
			f.Content = new(content.String)
		}
		if args.Valid && args.String != "" {
			f.Args = new(args.String)
		}
		if category.Valid {
			f.Category = new(category.String)
		}
		f.OpenCount = new(openCount.Int64)
		if lastOpened.Valid {
			f.LastOpened = new(lastOpened.Int64)
		}
		if createdAt.Valid {
			f.CreatedAt = new(createdAt.Int64)
		}
		if modifiedAt.Valid {
			f.ModifiedAt = new(modifiedAt.Int64)
		}
		if notes.Valid {
			f.Notes = new(notes.String)
		}
		f.IsPinned = new(pinned.Int64 != 0)
		f.DirSizeCalculated = new(f.Type != "directory")
		f.IsReparsePoint = new(false)
		files = append(files, f)
	}
	return files, rows.Err()
}

func (s *Store) SaveCategories(cats []model.Category) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM categories"); err != nil {
		return err
	}
	for _, c := range cats {
		if _, err := tx.Exec(
			"INSERT OR REPLACE INTO categories (id, parent_id, name, icon, sort_order) VALUES (?, ?, ?, ?, ?)",
			c.ID, c.ParentID, c.Name, c.Icon, c.SortOrder); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) LoadCategories() ([]model.Category, error) {
	rows, err := s.db.Query("SELECT id, parent_id, name, icon, sort_order FROM categories ORDER BY sort_order ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cats := []model.Category{}
	for rows.Next() {
		var (
			c        model.Category
			parentID sql.NullString
			icon     sql.NullString
			order    sql.NullInt64
		)
		if err := rows.Scan(&c.ID, &parentID, &c.Name, &icon, &order); err != nil {
			return nil, err
		}
		if parentID.Valid {
			c.ParentID = new(parentID.String)
		}
		if icon.Valid {
			c.Icon = new(icon.String)
		}
		c.SortOrder = int32(order.Int64)
		cats = append(cats, c)
	}
	return cats, rows.Err()
}

func (s *Store) RenameCategory(id, name string) error {
	_, err := s.db.Exec("UPDATE categories SET name = ? WHERE id = ?", name, id)
	return err
}

func (s *Store) DeleteCategory(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM categories WHERE id = ?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM files WHERE category = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// AddFavorite pins path. An already-pinned path is returned unchanged: the
// INSERT OR IGNORE may insert nothing, so the row is read back by path.
func (s *Store) AddFavorite(path, name string) (model.Favorite, error) {
	path = strings.TrimSpace(path)
	if strings.TrimSpace(name) == "" {
		base := filepath.Base(path)
		if base == "." || base == string(filepath.Separator) || base == path && path == "" {
			base = "Favorite"
		}
		name = base
	} else {
		name = strings.TrimSpace(name)
	}

	var maxOrder sql.NullInt64
	if err := s.db.QueryRow("SELECT COALESCE(MAX(sort_order), -1) FROM favorites").Scan(&maxOrder); err != nil {
		return model.Favorite{}, err
	}
	order := maxOrder.Int64 + 1

	if _, err := s.db.Exec(`INSERT OR IGNORE INTO favorites (name, path, sort_order, open_count)
  SELECT ?1, ?2, ?3, COALESCE((SELECT open_count FROM files WHERE files.path = ?2), 0)`,
		name, path, order); err != nil {
		return model.Favorite{}, err
	}
	return s.favoriteByPath(path)
}

func (s *Store) favoriteByPath(path string) (model.Favorite, error) {
	var (
		f     model.Favorite
		order sql.NullInt64
		count sql.NullInt64
	)
	err := s.db.QueryRow(
		"SELECT id, name, path, sort_order, open_count FROM favorites WHERE path = ?", path).
		Scan(&f.ID, &f.Name, &f.Path, &order, &count)
	if err != nil {
		return model.Favorite{}, err
	}
	f.SortOrder = int32(order.Int64)
	f.OpenCount = count.Int64
	return f, nil
}

func (s *Store) RemoveFavorite(path string) error {
	_, err := s.db.Exec("DELETE FROM favorites WHERE path = ?", path)
	return err
}

func (s *Store) Favorites() ([]model.Favorite, error) {
	rows, err := s.db.Query("SELECT id, name, path, sort_order, open_count FROM favorites ORDER BY open_count DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	favs := []model.Favorite{}
	for rows.Next() {
		var (
			f     model.Favorite
			order sql.NullInt64
			count sql.NullInt64
		)
		if err := rows.Scan(&f.ID, &f.Name, &f.Path, &order, &count); err != nil {
			return nil, err
		}
		f.SortOrder = int32(order.Int64)
		f.OpenCount = count.Int64
		favs = append(favs, f)
	}
	return favs, rows.Err()
}

func (s *Store) IsFavorite(path string) (bool, error) {
	var count int64
	if err := s.db.QueryRow("SELECT COUNT(*) FROM favorites WHERE path = ?", path).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// IncrementOpenCount bumps files and favorites independently; a path matching
// nothing is a silent success.
func (s *Store) IncrementOpenCount(path string) error {
	path = strings.TrimSpace(path)
	now := nowMillis()
	if _, err := s.db.Exec(
		"UPDATE files SET open_count = open_count + 1, last_opened = ?2 WHERE path = ?1",
		path, now); err != nil {
		return err
	}
	_, err := s.db.Exec(
		"UPDATE favorites SET open_count = open_count + 1, last_opened = ?2 WHERE path = ?1",
		path, now)
	return err
}

func (s *Store) FolderSizes() (map[string]int64, error) {
	rows, err := s.db.Query("SELECT path, size FROM folder_sizes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	sizes := map[string]int64{}
	for rows.Next() {
		var (
			path string
			size sql.NullInt64
		)
		if err := rows.Scan(&path, &size); err != nil {
			return nil, err
		}
		sizes[path] = size.Int64
	}
	return sizes, rows.Err()
}

func (s *Store) SetFolderSize(path string, size int64) error {
	_, err := s.db.Exec(
		"INSERT OR REPLACE INTO folder_sizes (path, size, last_updated) VALUES (?, ?, ?)",
		path, size, nowSeconds())
	return err
}

// launcherStateJSON is the on-disk shape of launcher_state.json. Reads accept
// both camelCase (what this app writes) and snake_case (what an older build
// could have written).
type launcherStateJSON struct {
	CurrentCategory *string `json:"currentCategory"`
	SortMethod      *string `json:"sortMethod"`
	SortOrder       *string `json:"sortOrder"`
	ClassifyMethod  *string `json:"classifyMethod"`
	ExplorerPath    *string `json:"explorerPath"`

	CurrentCategoryAlt *string `json:"current_category"`
	SortMethodAlt      *string `json:"sort_method"`
	SortOrderAlt       *string `json:"sort_order"`
	ClassifyMethodAlt  *string `json:"classify_method"`
	ExplorerPathAlt    *string `json:"explorer_path"`
}

func (raw launcherStateJSON) toState() model.LauncherState {
	st := model.DefaultLauncherState()
	if raw.CurrentCategory != nil {
		st.CurrentCategory = *raw.CurrentCategory
	} else if raw.CurrentCategoryAlt != nil {
		st.CurrentCategory = *raw.CurrentCategoryAlt
	}
	if raw.SortMethod != nil {
		st.SortMethod = *raw.SortMethod
	} else if raw.SortMethodAlt != nil {
		st.SortMethod = *raw.SortMethodAlt
	}
	if raw.SortOrder != nil {
		st.SortOrder = *raw.SortOrder
	} else if raw.SortOrderAlt != nil {
		st.SortOrder = *raw.SortOrderAlt
	}
	if raw.ClassifyMethod != nil {
		st.ClassifyMethod = *raw.ClassifyMethod
	} else if raw.ClassifyMethodAlt != nil {
		st.ClassifyMethod = *raw.ClassifyMethodAlt
	}
	if raw.ExplorerPath != nil {
		st.ExplorerPath = raw.ExplorerPath
	} else if raw.ExplorerPathAlt != nil {
		st.ExplorerPath = raw.ExplorerPathAlt
	}
	return st
}

func decodeLauncherState(data []byte) (model.LauncherState, bool) {
	var raw launcherStateJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return model.LauncherState{}, false
	}
	return raw.toState(), true
}

type launcherStateOut struct {
	CurrentCategory string  `json:"currentCategory"`
	SortMethod      string  `json:"sortMethod"`
	SortOrder       string  `json:"sortOrder"`
	ClassifyMethod  string  `json:"classifyMethod"`
	ExplorerPath    *string `json:"explorerPath"`
}

// LoadLauncherState never fails: file, then the settings table, then defaults.
func (s *Store) LoadLauncherState() model.LauncherState {
	if data, err := os.ReadFile(filepath.Join(s.dir, launcherStateFileName)); err == nil {
		if st, ok := decodeLauncherState(data); ok {
			return model.SanitizeLauncherState(st)
		}
	}
	var value string
	if err := s.db.QueryRow("SELECT value FROM settings WHERE key = 'launcher_state' LIMIT 1").Scan(&value); err == nil {
		if st, ok := decodeLauncherState([]byte(value)); ok {
			return model.SanitizeLauncherState(st)
		}
	}
	return model.SanitizeLauncherState(model.DefaultLauncherState())
}

func (s *Store) SaveLauncherState(st model.LauncherState) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	st = model.SanitizeLauncherState(st)
	data, err := json.MarshalIndent(launcherStateOut{
		CurrentCategory: st.CurrentCategory,
		SortMethod:      st.SortMethod,
		SortOrder:       st.SortOrder,
		ClassifyMethod:  st.ClassifyMethod,
		ExplorerPath:    st.ExplorerPath,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, launcherStateFileName), data, 0o644)
}

// LoadSettings returns (nil, nil) when settings.json does not exist.
func (s *Store) LoadSettings() (*model.Settings, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, settingsFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st, err := model.ParseSettings(data)
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Store) SaveSettings(st *model.Settings) error {
	if st == nil {
		return errors.New("settings is nil")
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	normalized := model.NormalizeSettings(*st)
	data, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, settingsFileName), data, 0o644)
}
