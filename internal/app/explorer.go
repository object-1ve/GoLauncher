package app

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/object-1ve/GoLauncher/internal/fsx"
	"github.com/object-1ve/GoLauncher/internal/model"
	"github.com/object-1ve/GoLauncher/internal/win"
)

var (
	backIcon    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M19 12H5"/><path d="m12 19-7-7 7-7"/></svg>`))
	homeIcon    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m3 10 9-7 9 7v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><path d="M9 22V12h6v10"/></svg>`))
	chevronIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m9 18 6-6-6-6"/></svg>`))
)

// explorerState is the built-in file manager.
type explorerState struct {
	path     string
	history  []string
	files    []model.FileInfo
	loading  bool
	err      string
	viewMode string // "grid" | "list"
	sortKey  string // "name" | "size" | "modified_at"
	sortAsc  bool
	selected int
	grid     ui.GridState
	list     ui.ListState

	renaming   bool
	renamePath string
	renameText string

	creating     bool
	createIsDir  bool
	createName   string
	createParent string

	clipboard    string
	clipboardCut bool

	favOpen bool

	sizeMu     sync.Mutex
	sizeTaskID string
	sizePaths  map[string]bool
}

// load lists path on a goroutine and publishes the result on the main thread.
func (e *explorerState) load(a *App, path string) {
	e.loading = true
	e.err = ""
	e.renaming = false
	e.creating = false
	target := path
	go func() {
		cached, _ := a.Store.FolderSizes()
		files, err := fsx.ListDirectory(target, cached)
		mygo.RunOnMain(func() {
			e.loading = false
			if err != nil {
				e.err = err.Error()
				if len(e.history) > 1 {
					e.history = e.history[:len(e.history)-1]
					e.path = e.history[len(e.history)-1]
				}
			} else {
				e.files = files
				e.path = target
				e.selected = -1
			}
			a.persistExplorerPath()
			a.redraw()
		})
	}()
}

func (a *App) persistExplorerPath() {
	p := a.Explorer.path
	a.State.ExplorerPath = &p
	a.markDirty(dirtyFlags{state: true})
}

// navigate pushes path onto the history and loads it.
func (a *App) navigate(path string) {
	if path == a.Explorer.path {
		a.Explorer.load(a, path)
		return
	}
	a.Explorer.history = append(a.Explorer.history, path)
	a.Explorer.load(a, path)
}

func (a *App) goBack() {
	e := &a.Explorer
	if len(e.history) <= 1 {
		return
	}
	e.history = e.history[:len(e.history)-1]
	e.load(a, e.history[len(e.history)-1])
}

// sorted returns the explorer entries in the current sort order.
func (e *explorerState) sorted() []model.FileInfo {
	out := append([]model.FileInfo(nil), e.files...)
	less := func(x, y model.FileInfo) bool {
		switch e.sortKey {
		case "size":
			return x.Size < y.Size
		case "modified_at":
			return derefInt64(x.ModifiedAt) < derefInt64(y.ModifiedAt)
		default:
			return strings.ToLower(x.Name) < strings.ToLower(y.Name)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if e.sortAsc {
			return less(out[i], out[j])
		}
		return less(out[j], out[i])
	})
	return out
}

func (a *App) explorer(c *ui.Context) {
	t := c.Theme()
	e := &a.Explorer
	ui.Column(c).Grow(1).FillHeight().Children(func() {
		a.explorerHeader(c)
		if e.err != "" {
			ui.Text(c, "无法读取目录: "+e.err).Padding(8, 12).FontSize(12).TextColor(t.Danger)
		}
		body := ui.Column(c).Grow(1).FillHeight()
		body.Children(func() {
			switch {
			case e.loading:
				ui.Column(c).Fill().Center().Children(func() { ui.Spinner(c) })
			case len(e.files) == 0 && !e.creating:
				ui.Column(c).Fill().Center().Gap(6).Children(func() {
					ui.Text(c, "此文件夹为空").FontSize(13).TextColor(t.TextMuted)
				})
			case e.viewMode == "list":
				a.explorerList(c)
			default:
				a.explorerGrid(c)
			}
		})
		if files := body.DroppedFiles(); len(files) > 0 {
			a.explorerDropFiles(files)
		}
		body.ContextMenu(func(m *ui.Menu) { a.explorerEmptyMenu(c, m) })
	})
}

func (a *App) explorerHeader(c *ui.Context) {
	t := c.Theme()
	e := &a.Explorer
	ui.Column(c).Background(t.Surface).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		ui.Row(c).Padding(8, 10).Gap(6).AlignItems(ui.Center).Children(func() {
			back := ui.Button(c, "").Width(34).Label("返回").Disabled(len(e.history) <= 1)
			back.Children(func() { ui.Icon(c, backIcon).FontSize(15) })
			if back.Clicked() {
				a.goBack()
			}
			home := ui.Button(c, "").Width(34).Label("此电脑")
			home.Children(func() { ui.Icon(c, homeIcon).FontSize(15) })
			if home.Clicked() {
				a.navigate("")
			}
			if ui.Button(c, "终端").Clicked() {
				a.openTerminal(e.path)
			}
			if ui.Button(c, "资源管理器").Clicked() {
				a.openPath(e.path, "")
			}
			fav := a.isFavorite(e.path)
			if ui.Button(c, favLabel(fav)).Clicked() {
				a.toggleFavorite(e.path)
			}
			ui.Spacer(c)
			view := 0
			if e.viewMode == "list" {
				view = 1
			}
			if seg := ui.Segmented(c, &view, "图标", "列表"); seg.Changed() {
				if view == 0 {
					e.viewMode = "grid"
				} else {
					e.viewMode = "list"
				}
			}
		})
		parts := pathParts(e.path)
		ui.Row(c).Padding(0, 10, 6, 10).Gap(4).AlignItems(ui.Center).Children(func() {
			if ui.Button(c, "此电脑").Clicked() {
				a.navigate("")
			}
			for i, p := range parts {
				ui.Icon(c, chevronIcon).FontSize(12).TextColor(t.TextMuted)
				if ui.Button(c, p).Clicked() {
					a.navigate(strings.Join(parts[:i+1], string(filepath.Separator)))
				}
			}
		})
		if e.favOpen {
			a.favoritesBar(c)
		}
	})
}

func favLabel(fav bool) string {
	if fav {
		return "★ 已收藏"
	}
	return "☆ 收藏"
}

func pathParts(path string) []string {
	if path == "" {
		return nil
	}
	trimmed := strings.TrimSuffix(path, `\`)
	parts := strings.Split(trimmed, `\`)
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) favoritesBar(c *ui.Context) {
	t := c.Theme()
	if len(a.Favorites) == 0 {
		ui.Text(c, "暂无收藏的路径").Padding(4, 10, 8, 10).FontSize(12).TextColor(t.TextMuted)
		return
	}
	ui.Scroll(c).MaxHeight(120).Children(func() {
		for _, f := range a.Favorites {
			fav := f
			row := ui.Row(c).Key(fav.Path).Padding(4, 10).Gap(8).AlignItems(ui.Center).Radius(6)
			if row.Hovered() {
				row.Background(t.SurfaceHover)
			}
			row.Children(func() {
				ui.Text(c, "★").TextColor(t.Warning)
				ui.Text(c, fav.Name).FontSize(12).SingleLine()
				ui.Text(c, fav.Path).FontSize(11).TextColor(t.TextMuted).SingleLine().Grow(1)
				if fav.OpenCount > 0 {
					ui.Text(c, "×"+itoa(fav.OpenCount)).FontSize(11).TextColor(t.TextMuted)
				}
				if ui.Button(c, "✕").Width(26).Clicked() {
					a.removeFavorite(fav.Path)
				}
			})
			if row.Clicked() {
				a.navigate(fav.Path)
			}
		}
	})
}

func (a *App) explorerGrid(c *ui.Context) {
	e := &a.Explorer
	files := e.sorted()
	icon := float32(a.Settings.Appearance.IconSize)
	e.grid.Key = func(i int) any { return files[i].Path }
	e.grid.Label = func(i int) string { return files[i].Name }
	e.grid.Selected = &e.selected
	grid := ui.GridView(c, &e.grid, len(files), icon+64, icon+50, func(i int) {
		a.explorerItem(c, files[i], icon)
	}).Grow(1).Padding(8).Gap(4)
	if grid.Submitted() {
		a.openExplorerItem(files, e.selected)
	}
}

func (a *App) explorerList(c *ui.Context) {
	t := c.Theme()
	e := &a.Explorer
	files := e.sorted()
	ui.Row(c).Padding(6, 12).Gap(8).Background(t.Surface).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		for _, col := range []struct{ key, label string }{
			{"name", "名称"}, {"size", "大小"}, {"modified_at", "修改时间"},
		} {
			label := col.label
			if e.sortKey == col.key {
				if e.sortAsc {
					label += " ▲"
				} else {
					label += " ▼"
				}
			}
			key := col.key
			if ui.Button(c, label).Clicked() {
				if e.sortKey == key {
					e.sortAsc = !e.sortAsc
				} else {
					e.sortKey, e.sortAsc = key, true
				}
			}
		}
	})
	e.list.Key = func(i int) any { return files[i].Path }
	e.list.Label = func(i int) string { return files[i].Name }
	e.list.Selected = &e.selected
	list := ui.List(c, &e.list, len(files), func(i int) {
		a.explorerRow(c, files[i])
	}).Grow(1).Padding(4)
	if list.Submitted() {
		a.openExplorerItem(files, e.selected)
	}
}

func (a *App) explorerItem(c *ui.Context, f model.FileInfo, icon float32) {
	t := c.Theme()
	cell := ui.Column(c).Key(f.Path).Padding(6).Gap(4).AlignItems(ui.Center).Radius(8)
	if f.IsReparsePoint != nil && *f.IsReparsePoint {
		cell.Opacity(0.75)
	}
	if cell.Hovered() {
		cell.Background(t.SurfaceHover)
	}
	cell.Children(func() {
		if a.Explorer.renaming && a.Explorer.renamePath == f.Path {
			if ui.TextInput(c, &a.Explorer.renameText).AutoFocus().Label("重命名").Submitted() {
				a.confirmRename()
			}
			return
		}
		if b := a.Icons.bitmap(f.Path, int(icon)); b != nil {
			ui.Image(c, b).Size(icon, icon).Fit(ui.Contain)
		} else {
			ui.Text(c, placeholderFor(f)).FontSize(icon * 0.8)
		}
		if f.IsReparsePoint != nil && *f.IsReparsePoint {
			ui.Text(c, "🔗").FontSize(10)
		}
		ui.Text(c, f.Name).FontSize(11).MaxLines(2).TextAlign(ui.Center).
			FixedLineHeight(14).TextColor(t.Text)
	})
	if cell.Clicked() {
		a.Explorer.selected = indexOfPath(a.Explorer.sorted(), f.Path)
	}
	if cell.DoubleClicked() {
		a.openExplorerItem([]model.FileInfo{f}, 0)
	}
	cell.ContextMenu(func(m *ui.Menu) { a.explorerItemMenu(c, m, f) })
}

func (a *App) explorerRow(c *ui.Context, f model.FileInfo) {
	t := c.Theme()
	ui.Row(c).Key(f.Path).Padding(6, 10).Gap(10).AlignItems(ui.Center).Radius(6).Children(func() {
		if a.Explorer.renaming && a.Explorer.renamePath == f.Path {
			if ui.TextInput(c, &a.Explorer.renameText).AutoFocus().Grow(1).Label("重命名").Submitted() {
				a.confirmRename()
			}
			return
		}
		if b := a.Icons.bitmap(f.Path, 24); b != nil {
			ui.Image(c, b).Size(20, 20).Fit(ui.Contain)
		} else {
			ui.Text(c, placeholderFor(f)).FontSize(14)
		}
		ui.Text(c, f.Name).FontSize(13).SingleLine().Grow(1)
		if f.Calculating {
			ui.Spinner(c)
		} else if f.Type == "directory" && (f.DirSizeCalculated == nil || !*f.DirSizeCalculated) {
			ui.Text(c, "-").FontSize(12).TextColor(t.TextMuted).Width(90).TextAlign(ui.End)
		} else {
			ui.Text(c, fsx.FormatSize(f.Size)).FontSize(12).TextColor(t.TextMuted).Width(90).TextAlign(ui.End)
		}
		ui.Text(c, formatMillis(derefInt64(f.ModifiedAt))).FontSize(12).TextColor(t.TextMuted).Width(150)
	})
}

func placeholderFor(f model.FileInfo) string {
	if f.Type == "directory" {
		return "📁"
	}
	return "📄"
}

func indexOfPath(files []model.FileInfo, path string) int {
	for i, f := range files {
		if f.Path == path {
			return i
		}
	}
	return -1
}

func (a *App) openExplorerItem(files []model.FileInfo, i int) {
	if i < 0 || i >= len(files) {
		return
	}
	f := files[i]
	if f.Type == "directory" {
		a.navigate(f.Path)
		return
	}
	a.openPath(f.Path, derefString(f.Args))
}

func (a *App) explorerItemMenu(c *ui.Context, m *ui.Menu, f model.FileInfo) {
	if m.Item("打开").Chosen() {
		a.openExplorerItem([]model.FileInfo{f}, 0)
	}
	if m.Item("窗口打开").Chosen() {
		a.openLocation(f.Path)
	}
	if m.Item("打开方式").Chosen() {
		a.openWith(f.Path)
	}
	if m.Item("重命名").Shortcut(0, ui.KeyF2).Chosen() {
		a.startRename(f)
	}
	if f.Type == "directory" {
		m.Submenu("新建", func(m *ui.Menu) {
			if m.Item("新建文件").Chosen() {
				a.startCreate(false, f.Path)
			}
			if m.Item("新建文件夹").Chosen() {
				a.startCreate(true, f.Path)
			}
		})
	}
	m.Submenu("添加到分类", func(m *ui.Menu) {
		for _, cat := range a.Categories {
			if m.Item(cat.Name).ID(cat.ID).Chosen() {
				a.addExplorerItemToCategory(f, cat.ID)
			}
		}
	})
	m.Separator()
	if m.Item("复制").Chosen() {
		a.Explorer.clipboard, a.Explorer.clipboardCut = f.Path, false
	}
	if m.Item("剪切").Chosen() {
		a.Explorer.clipboard, a.Explorer.clipboardCut = f.Path, true
	}
	if m.Item("复制路径").Chosen() {
		c.WriteClipboardThen(f.Path, func(err error) {
			if err == nil {
				a.toast("已复制路径", "success")
			}
		})
	}
	m.Separator()
	if m.Item("删除").Danger().Chosen() {
		a.deleteToTrash(f.Path)
	}
	if m.Item("计算全部文件大小").Chosen() {
		a.calculateFolderSizes()
	}
}

func (a *App) explorerEmptyMenu(c *ui.Context, m *ui.Menu) {
	m.Submenu("新建", func(m *ui.Menu) {
		if m.Item("新建文件").Chosen() {
			a.startCreate(false, a.Explorer.path)
		}
		if m.Item("新建文件夹").Chosen() {
			a.startCreate(true, a.Explorer.path)
		}
	})
	m.Submenu("展示方式", func(m *ui.Menu) {
		if m.Item("大图标").Radio(a.Explorer.viewMode == "grid").Chosen() {
			a.Explorer.viewMode = "grid"
		}
		if m.Item("列表").Radio(a.Explorer.viewMode == "list").Chosen() {
			a.Explorer.viewMode = "list"
		}
	})
	m.Separator()
	if m.Item("粘贴").Disabled(a.Explorer.clipboard == "").Chosen() {
		a.paste()
	}
	if m.Item("刷新").Chosen() {
		a.Explorer.load(a, a.Explorer.path)
	}
	if m.Item("计算全部文件大小").Chosen() {
		a.calculateFolderSizes()
	}
}

// ------------------------------------------------------------------ actions

func (a *App) startRename(f model.FileInfo) {
	a.Explorer.renaming = true
	a.Explorer.renamePath = f.Path
	a.Explorer.renameText = f.Name
}

func (a *App) confirmRename() {
	e := &a.Explorer
	if !e.renaming {
		return
	}
	src, name := e.renamePath, e.renameText
	e.renaming = false
	if name == "" || name == filepath.Base(src) {
		return
	}
	go func() {
		_, err := fsx.Rename(src, name)
		mygo.RunOnMain(func() {
			if err != nil {
				a.toast(err.Error(), "error")
			}
			e.load(a, e.path)
		})
	}()
}

func (a *App) startCreate(isDir bool, parent string) {
	e := &a.Explorer
	e.creating = true
	e.createIsDir = isDir
	e.createName = ""
	e.createParent = parent
}

func (a *App) confirmCreate() {
	e := &a.Explorer
	if !e.creating {
		return
	}
	name, parent, isDir := e.createName, e.createParent, e.createIsDir
	e.creating = false
	if name == "" || parent == "" {
		return
	}
	go func() {
		var err error
		if isDir {
			_, err = fsx.CreateFolder(parent, name)
		} else {
			_, err = fsx.CreateFile(parent, name)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				a.toast(err.Error(), "error")
			}
			e.load(a, e.path)
		})
	}()
}

func (a *App) paste() {
	e := &a.Explorer
	src, cut, dst := e.clipboard, e.clipboardCut, e.path
	if src == "" || dst == "" {
		return
	}
	go func() {
		var err error
		if cut {
			err = fsx.Move(src, dst)
		} else {
			err = fsx.Copy(src, dst)
		}
		mygo.RunOnMain(func() {
			if err != nil {
				a.toast(err.Error(), "error")
			} else if cut {
				e.clipboard = ""
			}
			e.load(a, e.path)
		})
	}()
}

func (a *App) deleteToTrash(path string) {
	go func() {
		err := win.Trash(path)
		mygo.RunOnMain(func() {
			if err != nil {
				a.toast("移到回收站失败: "+err.Error(), "error")
			}
			a.Explorer.load(a, a.Explorer.path)
		})
	}()
}

func (a *App) explorerDropFiles(paths []string) {
	dst := a.Explorer.path
	if dst == "" {
		return
	}
	go func() {
		var failed int
		for _, p := range paths {
			if err := fsx.Copy(p, dst); err != nil {
				failed++
			}
		}
		mygo.RunOnMain(func() {
			if failed > 0 {
				a.toast(itoa(int64(failed))+" 个项目复制失败", "error")
			}
			a.Explorer.load(a, dst)
		})
	}()
}

func (a *App) addExplorerItemToCategory(f model.FileInfo, category string) {
	path := f.Path
	go func() {
		info, err := buildFileInfo(path)
		mygo.RunOnMain(func() {
			if err != nil {
				a.toast(err.Error(), "error")
				return
			}
			if a.HasFile(category, info.Path, derefString(info.Args)) {
				a.toast("该分类已存在此文件", "warning")
				return
			}
			cat := category
			info.Category = &cat
			info.ID = fsx.GenerateID()
			if info.Icon == "" {
				info.Icon = emojiFor(info)
			}
			a.Files[category] = append(a.Files[category], info)
			a.markDirty(dirtyFlags{files: true})
			a.toast("已添加到 "+a.CategoryName(category), "success")
		})
	}()
}

func (a *App) isFavorite(path string) bool {
	for _, f := range a.Favorites {
		if f.Path == path {
			return true
		}
	}
	return false
}

func (a *App) toggleFavorite(path string) {
	if path == "" {
		return
	}
	if a.isFavorite(path) {
		a.removeFavorite(path)
		return
	}
	fav, err := a.Store.AddFavorite(path, "")
	if err != nil {
		a.toast("收藏失败: "+err.Error(), "error")
		return
	}
	a.Favorites = append(a.Favorites, fav)
	a.Explorer.favOpen = true
	a.redraw()
}

func (a *App) removeFavorite(path string) {
	if err := a.Store.RemoveFavorite(path); err != nil {
		a.toast("取消收藏失败: "+err.Error(), "error")
	}
	for i, f := range a.Favorites {
		if f.Path == path {
			a.Favorites = append(a.Favorites[:i], a.Favorites[i+1:]...)
			break
		}
	}
	a.redraw()
}

// calculateFolderSizes starts the background folder-size job for the
// directories of the current view, at most five at a time.
func (a *App) calculateFolderSizes() {
	e := &a.Explorer
	var dirs []model.FileInfo
	for _, f := range e.files {
		if f.Type == "directory" && (f.DirSizeCalculated == nil || !*f.DirSizeCalculated) {
			dirs = append(dirs, f)
		}
	}
	if len(dirs) == 0 {
		a.toast("没有可计算的文件夹", "warning")
		return
	}
	taskID := fsx.GenerateID()
	e.sizeMu.Lock()
	e.sizeTaskID = taskID
	e.sizePaths = map[string]bool{}
	for _, d := range dirs {
		e.sizePaths[d.Path] = true
	}
	e.sizeMu.Unlock()
	for i := range e.files {
		if e.sizePaths[e.files[i].Path] {
			e.files[i].Calculating = true
		}
	}
	a.redraw()

	queue := make(chan string, len(dirs))
	for _, d := range dirs {
		queue <- d.Path
	}
	close(queue)
	workers := min(len(dirs), 5)
	for range workers {
		go func() {
			for path := range queue {
				size, err := fsx.DirSize(path)
				if err == nil {
					_ = a.Store.SetFolderSize(path, size)
				}
				mygo.RunOnMain(func() { a.applyFolderSize(taskID, path, size, err) })
			}
		}()
	}
	go func() {
		for range workers {
		}
		mygo.RunOnMain(func() {
			e.sizeMu.Lock()
			done := e.sizeTaskID == taskID
			e.sizeMu.Unlock()
			if done {
				a.toast("文件夹大小计算完成", "success")
				a.redraw()
			}
		})
	}()
}

func (a *App) applyFolderSize(taskID, path string, size int64, err error) {
	e := &a.Explorer
	e.sizeMu.Lock()
	stale := e.sizeTaskID != taskID
	e.sizeMu.Unlock()
	if stale {
		return
	}
	for i := range e.files {
		if e.files[i].Path != path {
			continue
		}
		e.files[i].Calculating = false
		if err == nil {
			e.files[i].Size = size
			calculated := true
			e.files[i].DirSizeCalculated = &calculated
		}
	}
	a.redraw()
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func formatMillis(ms int64) string {
	if ms == 0 {
		return "-"
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04")
}
