package app

import (
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/object-1ve/GoLauncher/internal/fsx"
	"github.com/object-1ve/GoLauncher/internal/model"
	"github.com/object-1ve/GoLauncher/internal/store"
)

// App is the whole application state. It is read and written on the main
// thread only; background work publishes through mygo.RunOnMain.
type App struct {
	Store *store.Store

	Settings model.Settings
	State    model.LauncherState

	// Categories in sidebar order; Files is keyed by category id and also
	// holds the special "start_menu" bucket.
	Categories []model.Category
	Files      map[string][]model.FileInfo
	Favorites  []model.Favorite

	Search   searchState
	Launcher launcherState
	FileInfo fileInfoState

	Explorer   explorerState
	SettingsUI settingsState
	Update     updateState

	// Windows and tray, set once the app is ready.
	Win         *mygo.Window
	SettingsWin *mygo.Window
	Tray        *mygo.Tray

	Icons *iconCache
	Logo  *ui.Bitmap

	dirty     dirtyFlags
	flushWake chan struct{}
	trayIcon  []byte

	// existence checks run off the main thread; one at a time, with at most
	// one pending rerun after rapid category switches.
	existsBusy    bool
	existsPending bool

	pendingToasts []ui.Toast
}

type dirtyFlags struct {
	files      bool
	categories bool
	state      bool
	settings   bool
}

// New returns an App with its state loaded from the store. It does not touch
// the desktop; call Start once mygo is ready.
func New(st *store.Store) *App {
	a := &App{
		Store:     st,
		Files:     map[string][]model.FileInfo{},
		Icons:     newIconCache(),
		flushWake: make(chan struct{}, 1),
	}
	a.Icons.onReady = a.redraw
	a.Settings = model.DefaultSettings()
	if s, err := st.LoadSettings(); err == nil && s != nil {
		a.Settings = *s
	}
	a.State = st.LoadLauncherState()
	a.Categories = loadCategories(st)
	a.Files = loadFiles(st, a.Categories)
	a.Favorites, _ = st.Favorites()
	a.Explorer.path = derefString(a.State.ExplorerPath)
	a.Explorer.history = []string{a.Explorer.path}
	a.Explorer.viewMode = "grid"
	a.Explorer.sortKey = "name"
	a.Explorer.sortAsc = true
	a.Explorer.selected = -1
	return a
}

// Start applies the settings that need a running app, loads the explorer's
// directory and starts the persistence loop. Call from App.WhenReady.
func (a *App) Start() {
	a.Icons.refreshScale()
	a.applySettings()
	a.Explorer.load(a, a.Explorer.path)
	a.CheckExistence()
	go a.flushLoop()
}

// View is the main window's view.
func (a *App) View(c *ui.Context) { a.view(c) }

// SetTray builds the notification-area icon. newTray is mygo.NewTray, passed
// in so this package stays testable without a running app.
func (a *App) SetTray(newTray func(mygo.TrayOptions) (*mygo.Tray, error)) {
	a.loadLogo()
	icon := a.trayIcon
	if len(icon) == 0 {
		icon = defaultTrayIcon()
	}
	tray, err := newTray(mygo.TrayOptions{ID: "golauncher", Icon: icon, ToolTip: "GoLauncher"})
	if err != nil {
		a.toast("无法创建托盘图标: "+err.Error(), "error")
		return
	}
	a.Tray = tray
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{ID: "show", Label: "显示主窗口", Click: func(*mygo.MenuItem, *mygo.Window) { a.ShowMain() }},
		mygo.Separator(),
		{ID: "quit", Label: "退出", Click: func(*mygo.MenuItem, *mygo.Window) { a.Quit() }},
	})
	tray.SetMenu(menu)
	tray.OnClick(a.toggleVisible)
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { tray.Destroy() })
}

// ApplyShortcuts registers the global shortcuts from the settings.
func (a *App) ApplyShortcuts() { a.applyShortcuts() }

// ShowMain brings the main window to the front.
func (a *App) ShowMain() { a.showMain() }

// DropFiles adds dropped paths to a category.
func (a *App) DropFiles(paths []string, target string) { a.dropFiles(paths, target) }

// CheckUpdate looks for a newer build.
func (a *App) CheckUpdate(manual bool) { a.checkUpdate(manual) }

// Quit flushes state and ends the app.
func (a *App) Quit() {
	a.Flush()
	mygo.App.Quit()
}

// ---------------------------------------------------------------- categories

func loadCategories(st *store.Store) []model.Category {
	cats, err := st.LoadCategories()
	if err != nil || len(cats) == 0 {
		return []model.Category{{ID: "main", Name: "main"}}
	}
	return cats
}

// CategoryIDs returns the user category ids in sidebar order.
func (a *App) CategoryIDs() []string {
	ids := make([]string, 0, len(a.Categories))
	for _, c := range a.Categories {
		ids = append(ids, c.ID)
	}
	return ids
}

// CategoryName returns the display name of a category id, including the
// three special ones.
func (a *App) CategoryName(id string) string {
	switch id {
	case model.CategoryAllFiles:
		return "全部文件"
	case model.CategoryFileExplorer:
		return "资源管理器"
	case model.CategoryStartMenu:
		return "开始菜单"
	}
	for _, c := range a.Categories {
		if c.ID == id {
			return c.Name
		}
	}
	return id
}

// DefaultCategory is where dropped files go when the drop target is one of
// the special categories.
func (a *App) DefaultCategory() string {
	if len(a.Categories) > 0 {
		return a.Categories[0].ID
	}
	return "main"
}

// AddCategory appends a category and returns its id.
func (a *App) AddCategory(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	id := fsx.GenerateID()
	a.Categories = append(a.Categories, model.Category{ID: id, Name: name, SortOrder: int32(len(a.Categories))})
	a.Files[id] = nil
	a.markDirty(dirtyFlags{categories: true, state: true})
	return id
}

// RenameCategory renames a category in place.
func (a *App) RenameCategory(id, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	for i := range a.Categories {
		if a.Categories[i].ID == id {
			a.Categories[i].Name = name
			a.markDirty(dirtyFlags{categories: true})
			return
		}
	}
}

// DeleteCategory removes a category and its files.
func (a *App) DeleteCategory(id string) {
	for i, c := range a.Categories {
		if c.ID == id {
			a.Categories = append(a.Categories[:i], a.Categories[i+1:]...)
			break
		}
	}
	delete(a.Files, id)
	if a.State.CurrentCategory == id {
		a.State.CurrentCategory = model.CategoryAllFiles
	}
	a.markDirty(dirtyFlags{categories: true, files: true, state: true})
}

// ------------------------------------------------------------------- files

func loadFiles(st *store.Store, cats []model.Category) map[string][]model.FileInfo {
	out := map[string][]model.FileInfo{model.CategoryStartMenu: nil}
	for _, c := range cats {
		out[c.ID] = nil
	}
	loaded, err := st.LoadFiles()
	if err != nil {
		return out
	}
	fallback := "main"
	if len(cats) > 0 {
		fallback = cats[0].ID
	}
	for _, f := range loaded {
		target := derefString(f.Category)
		if _, ok := out[target]; !ok {
			target = fallback
		}
		f.Category = &target
		out[target] = append(out[target], f)
	}
	return out
}

// AllFiles flattens every category's files.
func (a *App) AllFiles() []model.FileInfo {
	var all []model.FileInfo
	for _, id := range a.CategoryIDs() {
		all = append(all, a.Files[id]...)
	}
	all = append(all, a.Files[model.CategoryStartMenu]...)
	return all
}

// CurrentFiles returns the files of the selected category, sorted the way
// the launcher state says. The special "all_files" category merges every
// user category.
func (a *App) CurrentFiles() []model.FileInfo {
	var files []model.FileInfo
	switch a.State.CurrentCategory {
	case model.CategoryAllFiles:
		files = append(files, a.AllFiles()...)
	case model.CategoryStartMenu:
		files = append(files, a.Files[model.CategoryStartMenu]...)
	default:
		files = append(files, a.Files[a.State.CurrentCategory]...)
	}
	return sortFiles(files, a.State.SortMethod, a.State.SortOrder)
}

// PinnedFiles splits files into the pinned ones and the rest.
func PinnedFiles(files []model.FileInfo) (pinned, rest []model.FileInfo) {
	for _, f := range files {
		if f.IsPinned != nil && *f.IsPinned {
			pinned = append(pinned, f)
		} else {
			rest = append(rest, f)
		}
	}
	return pinned, rest
}

func sortFiles(files []model.FileInfo, method, order string) []model.FileInfo {
	out := append([]model.FileInfo(nil), files...)
	desc := order == model.OrderDesc
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i], out[j]
		var less bool
		switch method {
		case model.SortByName:
			less = strings.ToLower(x.DisplayName) < strings.ToLower(y.DisplayName)
		case model.SortByCreatedAt:
			less = derefInt64(x.CreatedAt) < derefInt64(y.CreatedAt)
		default:
			less = derefInt64(x.OpenCount) < derefInt64(y.OpenCount)
		}
		if desc {
			return !less
		}
		return less
	})
	return out
}

// Group is one classify bucket of the launcher grid.
type Group struct {
	Label string
	Key   string
	Files []model.FileInfo
}

// GroupedFiles buckets files by the classify method: none, type or letter.
func GroupedFiles(files []model.FileInfo, method string) []Group {
	switch method {
	case model.ClassifyType:
		byType := map[string][]model.FileInfo{}
		var order []string
		for _, f := range files {
			if _, ok := byType[f.Type]; !ok {
				order = append(order, f.Type)
			}
			byType[f.Type] = append(byType[f.Type], f)
		}
		sort.Strings(order)
		groups := make([]Group, 0, len(order))
		for _, key := range order {
			groups = append(groups, Group{Key: key, Label: typeLabel(key), Files: byType[key]})
		}
		return groups
	case model.ClassifyLetter:
		byLetter := map[string][]model.FileInfo{}
		for _, f := range files {
			key := "#"
			if name := strings.TrimSpace(f.DisplayName); name != "" {
				if r := []rune(strings.ToUpper(name))[0]; r >= 'A' && r <= 'Z' {
					key = string(r)
				}
			}
			byLetter[key] = append(byLetter[key], f)
		}
		keys := make([]string, 0, len(byLetter))
		for k := range byLetter {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		groups := make([]Group, 0, len(keys))
		for _, key := range keys {
			groups = append(groups, Group{Key: key, Label: key, Files: byLetter[key]})
		}
		return groups
	}
	return []Group{{Key: "", Label: "", Files: files}}
}

func typeLabel(key string) string {
	switch key {
	case "directory":
		return "文件夹"
	case "exe":
		return "应用程序"
	case "":
		return "文件"
	}
	return strings.ToUpper(key) + " 文件"
}

// FileKey is the identity of a launcher entry: category, normalized path and args.
func FileKey(category, path, args string) string {
	return category + "::" + fsx.NormalizePathKey(path) + "::" + args
}

// HasFile reports whether a category already holds an entry for path+args.
func (a *App) HasFile(category, path, args string) bool {
	key := FileKey(category, path, args)
	for _, f := range a.Files[category] {
		if FileKey(category, f.Path, derefString(f.Args)) == key {
			return true
		}
	}
	return false
}

// RemoveFile deletes one entry from a category.
func (a *App) RemoveFile(category, id string) {
	files := a.Files[category]
	for i, f := range files {
		if f.ID == id {
			a.Files[category] = append(files[:i], files[i+1:]...)
			a.markDirty(dirtyFlags{files: true})
			return
		}
	}
}

// FindFile returns the entry with id in category.
func (a *App) FindFile(category, id string) (model.FileInfo, bool) {
	for _, f := range a.Files[category] {
		if f.ID == id {
			return f, true
		}
	}
	return model.FileInfo{}, false
}

// UpdateFile replaces the fields of one entry in place.
func (a *App) UpdateFile(category, id string, mutate func(*model.FileInfo)) {
	files := a.Files[category]
	for i := range files {
		if files[i].ID == id {
			mutate(&files[i])
			a.markDirty(dirtyFlags{files: true})
			return
		}
	}
}

// CopyFileToCategory copies an entry to another category.
func (a *App) CopyFileToCategory(from, id, to string) {
	f, ok := a.FindFile(from, id)
	if !ok || to == from || a.HasFile(to, f.Path, derefString(f.Args)) {
		return
	}
	f.ID = fsx.GenerateID()
	f.Category = &to
	a.Files[to] = append(a.Files[to], f)
	a.markDirty(dirtyFlags{files: true})
}

// MoveFileToCategory moves an entry to another category.
func (a *App) MoveFileToCategory(from, id, to string) {
	f, ok := a.FindFile(from, id)
	if !ok || to == from {
		return
	}
	a.RemoveFile(from, id)
	if a.HasFile(to, f.Path, derefString(f.Args)) {
		return
	}
	f.Category = &to
	a.Files[to] = append(a.Files[to], f)
	a.markDirty(dirtyFlags{files: true})
}

// TogglePin flips the pinned flag of an entry.
func (a *App) TogglePin(category, id string) {
	a.UpdateFile(category, id, func(f *model.FileInfo) {
		f.IsPinned = new(f.IsPinned == nil || !*f.IsPinned)
	})
}

// RefreshStartMenu rescans the Start menu and replaces its bucket.
func (a *App) RefreshStartMenu(scan func() ([]model.FileInfo, error)) {
	a.Launcher.refreshing = true
	a.redraw()
	go func() {
		items, err := scan()
		mygo.RunOnMain(func() {
			a.Launcher.refreshing = false
			if err != nil {
				a.toast("扫描开始菜单失败: "+err.Error(), "error")
			} else {
				a.Files[model.CategoryStartMenu] = items
				a.markDirty(dirtyFlags{files: true})
			}
			a.redraw()
		})
	}()
}

// CheckExistence refreshes the Exists flag off the main thread. One check runs
// at a time; a call during one requests a fresh pass after it, so switching
// categories quickly never piles up filesystem work.
func (a *App) CheckExistence() {
	if a.existsBusy {
		a.existsPending = true
		return
	}
	all := a.AllFiles()
	if len(all) == 0 {
		return
	}
	paths := make([]string, 0, len(all))
	seen := make(map[string]struct{}, len(all))
	for _, f := range all {
		if _, ok := seen[f.Path]; ok {
			continue
		}
		seen[f.Path] = struct{}{}
		paths = append(paths, f.Path)
	}

	a.existsBusy = true
	go func() {
		exists := fsx.PathsExist(paths)
		mygo.RunOnMain(func() {
			byPath := make(map[string]bool, len(paths))
			for i, p := range paths {
				byPath[p] = exists[i]
			}
			changed := false
			for _, list := range a.Files {
				for i := range list {
					if v, ok := byPath[list[i].Path]; ok && list[i].Exists != v {
						list[i].Exists = v
						changed = true
					}
				}
			}
			a.existsBusy = false
			if changed {
				a.redraw()
			}
			if a.existsPending {
				a.existsPending = false
				a.CheckExistence()
			}
		})
	}()
}

// ------------------------------------------------------------- persistence

func (a *App) markDirty(f dirtyFlags) {
	a.dirty.files = a.dirty.files || f.files
	a.dirty.categories = a.dirty.categories || f.categories
	a.dirty.state = a.dirty.state || f.state
	a.dirty.settings = a.dirty.settings || f.settings
	select {
	case a.flushWake <- struct{}{}:
	default:
	}
}

// flushLoop writes dirty state at most every 400 ms.
func (a *App) flushLoop() {
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	for range tick.C {
		select {
		case <-a.flushWake:
		default:
			continue
		}
		mygo.RunOnMain(a.Flush)
	}
}

// Flush writes whatever is dirty. It runs on the main thread.
func (a *App) Flush() {
	d := a.dirty
	a.dirty = dirtyFlags{}
	if d.files {
		if err := a.Store.SaveFiles(a.AllFiles()); err != nil {
			a.toast("保存文件失败: "+err.Error(), "error")
		}
	}
	if d.categories {
		if err := a.Store.SaveCategories(a.Categories); err != nil {
			a.toast("保存分类失败: "+err.Error(), "error")
		}
	}
	if d.state {
		a.State = model.SanitizeLauncherState(a.State)
		if err := a.Store.SaveLauncherState(a.State); err != nil {
			a.toast("保存界面状态失败: "+err.Error(), "error")
		}
	}
	if d.settings {
		s := a.Settings
		if err := a.Store.SaveSettings(&s); err != nil {
			a.toast("保存设置失败: "+err.Error(), "error")
		}
	}
}

// SetCategory selects a category and persists the choice.
func (a *App) SetCategory(id string) {
	if id == a.State.CurrentCategory {
		return
	}
	a.State.CurrentCategory = id
	a.markDirty(dirtyFlags{state: true})
	a.resetLauncherScroll()
	a.CheckExistence()
}

// SaveSettings applies and persists the settings.
func (a *App) SaveSettings() {
	a.Settings = model.NormalizeSettings(a.Settings)
	a.applySettings()
	a.markDirty(dirtyFlags{settings: true})
}

// applySettings pushes the settings that need a running app.
func (a *App) applySettings() {
	if a.Win != nil {
		a.Win.SetSkipTaskbar(a.Settings.General.HideTaskbar)
		a.Win.SetOpacity(a.Settings.Appearance.Transparency)
	}
	if a.SettingsWin != nil {
		a.SettingsWin.SetOpacity(a.Settings.Appearance.Transparency)
	}
	mygo.Theme.SetSource(themeSource(a.Settings.Appearance.Theme))
}

// ------------------------------------------------------------------ helpers

func (a *App) toast(msg, kind string) {
	a.pendingToasts = append(a.pendingToasts, ui.Toast{Title: msg, Type: kind})
	a.redraw()
}

func (a *App) redraw() {
	if a.Win != nil {
		a.Win.Invalidate()
	}
	if a.SettingsWin != nil {
		a.SettingsWin.Invalidate()
	}
}

// flushToasts hands the queued toasts to a context and empties the queue.
func (a *App) flushToasts(c *ui.Context) {
	for _, t := range a.pendingToasts {
		c.AddToast(t)
	}
	a.pendingToasts = a.pendingToasts[:0]
}

func themeSource(theme string) mygo.ThemeSource {
	switch theme {
	case "dark":
		return mygo.ThemeDark
	case "light":
		return mygo.ThemeLight
	}
	return mygo.ThemeSystem
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func emojiFor(f model.FileInfo) string {
	if f.Type == "directory" {
		return "📁"
	}
	switch f.Type {
	case "exe", "lnk", "msi":
		return "📦"
	case "png", "jpg", "jpeg", "gif", "bmp", "webp", "svg", "ico":
		return "🖼️"
	case "mp3", "wav", "flac", "ogg", "m4a":
		return "🎵"
	case "mp4", "mkv", "avi", "mov", "wmv":
		return "🎬"
	case "zip", "rar", "7z", "tar", "gz":
		return "🗜️"
	case "txt", "md", "log", "json", "yaml", "yml", "toml", "xml", "csv":
		return "📄"
	case "go", "rs", "py", "js", "ts", "c", "cpp", "h", "hpp", "java", "cs":
		return "💻"
	}
	return "📄"
}
