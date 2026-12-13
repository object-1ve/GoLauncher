package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/object-1ve/GoLauncher/internal/fsx"
	"github.com/object-1ve/GoLauncher/internal/model"
)

// searchState is the global search overlay.
type searchState struct {
	open    bool
	query   string
	results []model.FileInfo
	chosen  int
	list    ui.ListState
	input   ui.Handle
}

// launcherState is the per-category grid.
type launcherState struct {
	refreshing bool
	// A grid keeps its measured width and scroll offset across category
	// switches; otherwise the first frame of every switch has to guess the
	// columns and visibly lays the items out again.
	grid       ui.GridState
	pinnedGrid ui.GridState
	groupGrids map[string]*ui.GridState
}

// fileInfoState is the edit dialog of one launcher entry.
type fileInfoState struct {
	open     bool
	category string
	id       string
	name     string
	notes    string
	args     string
	pinned   bool
}

// view builds the main window: title bar, sidebar, content.
func (a *App) view(c *ui.Context) {
	t := c.Theme()
	if a.Settings.Appearance.Theme == "light" || a.Settings.Appearance.Theme == "dark" {
		c.SetTheme(a.theme())
		t = a.theme()
	}
	root := c.Root()
	root.Background(t.Background)

	bar := c.TitleBar()
	ui.Column(c).Fill().Children(func() {
		a.titleBar(c, bar)
		ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			a.sidebar(c)
			ui.Column(c).Grow(1).FillHeight().Children(func() {
				switch a.State.CurrentCategory {
				case model.CategoryFileExplorer:
					a.explorer(c)
				default:
					a.launcher(c)
				}
			})
		})
	})

	if a.Search.open {
		a.searchOverlay(c)
	}
	a.fileInfoDialog(c)
	a.updateDialog(c)
	a.askDialog(c, false)
}

// theme returns the app's own theme, derived from the desktop's and tinted
// with the colors the settings carry.
func (a *App) theme() *ui.Theme {
	t := *ui.LightTheme()
	if a.Settings.Appearance.Theme == "dark" {
		t = *ui.DarkTheme()
	}
	css := a.Settings.Appearance.CSS
	t.Accent = ui.Hex(css.PrimaryColor)
	t.AccentHover = ui.Hex(css.PrimaryColor).Mix(ui.Hex("#ffffff"), 0.15)
	t.AccentPressed = ui.Hex(css.PrimaryColor).Mix(ui.Hex("#000000"), 0.15)
	t.AccentText = ui.Hex("#ffffff")
	t.Background = ui.Hex(css.BackgroundColor)
	t.Text = ui.Hex(css.TextColor)
	t.Border = ui.Hex(css.BorderColor)
	t.SurfaceHover = ui.Hex(css.HoverColor)
	if r, ok := parsePx(css.BorderRadius); ok {
		t.Radius = r
	}
	return &t
}

func parsePx(s string) (float32, bool) {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "px"))
	if s == "" {
		return 0, false
	}
	v := 0.0
	for _, r := range s {
		if r < '0' || r > '9' {
			if r != '.' {
				return 0, false
			}
		}
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			v = v*10 + float64(r-'0')
		case r == '.':
			// Radius values in the settings are whole pixels; stop at a dot.
			return float32(v), true
		}
	}
	return float32(v), true
}

// titleBar is the frameless window's own bar: it drags the window and holds
// search, settings and the window controls.
func (a *App) titleBar(c *ui.Context, bar ui.TitleBar) {
	t := c.Theme()
	height := max(bar.Height, 32)
	row := ui.Row(c).Height(height).Padding(0, bar.Right+8, 0, bar.Left+12).
		AlignItems(ui.Center).Gap(8).DragWindow().Background(t.Surface)
	row.Children(func() {
		if a.Logo != nil {
			ui.Image(c, a.Logo).Size(20, 20).Fit(ui.Contain)
		} else {
			ui.Icon(c, searchIcon).FontSize(15).TextColor(t.TextMuted)
		}
		ui.Text(c, "GoLauncher").Bold().FontSize(13)
		ui.Spacer(c)
		if ui.Button(c, "搜索").Clicked() {
			a.openSearch()
		}
		if ui.Button(c, "设置").Clicked() {
			a.openSettings()
		}
		if ui.Button(c, "").Width(34).Label("最小化").Children(func() {
			ui.Icon(c, minimizeIcon).FontSize(14)
		}).Clicked() {
			a.Win.Minimize()
		}
		if ui.Button(c, "").Width(34).Label("最大化").Children(func() {
			ui.Icon(c, maximizeIcon).FontSize(14)
		}).Clicked() {
			a.Win.ToggleMaximize()
		}
	})
	if row.WindowDoubleClicked() {
		a.Win.ToggleMaximize()
	}
}

// sidebar is the category list. It takes dropped files and dropped tiles.
func (a *App) sidebar(c *ui.Context) {
	t := c.Theme()
	col := ui.Column(c).Width(float32(a.Settings.Appearance.SidebarWidth)).FillHeight().Background(t.Surface).
		BorderWidth(0, 1, 0, 0).BorderColor(t.Border)
	col.Children(func() {
		a.sidebarItem(c, model.CategoryAllFiles, "全部文件")
		a.sidebarItem(c, model.CategoryFileExplorer, "资源管理器")
		a.sidebarItem(c, model.CategoryStartMenu, "开始菜单")
		ui.Divider(c)
		ui.Scroll(c).Grow(1).Children(func() {
			for i := range a.Categories {
				cat := a.Categories[i]
				a.sidebarItem(c, cat.ID, cat.Name)
			}
		})
		if a.Launcher.refreshing {
			ui.Row(c).Padding(6, 10).Gap(6).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "扫描中…").FontSize(11).TextColor(t.TextMuted)
			})
		}
		if a.State.CurrentCategory == model.CategoryStartMenu {
			if ui.Button(c, "刷新程序列表").Margin(6).Clicked() {
				a.RefreshStartMenu(scanStartMenu)
			}
		}
	})
}

func (a *App) sidebarItem(c *ui.Context, id, name string) {
	t := c.Theme()
	active := a.State.CurrentCategory == id
	item := ui.Row(c).Key(id).Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(6).
		Margin(2, 6)
	_, dragOver := ui.DragOver[*tileRef](item)
	switch {
	case active:
		item.Background(t.Accent)
	case dragOver:
		item.Background(t.SurfaceHover).Border(1, t.Accent)
	}
	item.Children(func() {
		text := t.Text
		if active {
			text = t.AccentText
		}
		ui.Text(c, name).FontSize(13).TextColor(text).SingleLine().Grow(1)
	})
	if item.Clicked() {
		a.SetCategory(id)
	}
	if files := item.DroppedFiles(); len(files) > 0 {
		a.dropFiles(files, id)
	}
	if ref, ok := ui.Drop[*tileRef](item); ok && ref.category != id {
		a.MoveFileToCategory(ref.category, ref.id, id)
		a.toast("已移动到 "+a.CategoryName(id), "success")
	}
	item.ContextMenu(func(m *ui.Menu) {
		if id == model.CategoryAllFiles || id == model.CategoryFileExplorer || id == model.CategoryStartMenu {
			return
		}
		if m.Item("重命名").Chosen() {
			a.renameCategory(id)
		}
		if m.Item("删除").Danger().Chosen() {
			a.DeleteCategory(id)
		}
	})
}

// launcher is the icon grid of the selected category.
func (a *App) launcher(c *ui.Context) {
	t := c.Theme()
	files := a.CurrentFiles()
	pinned, rest := PinnedFiles(files)
	groups := GroupedFiles(rest, a.State.ClassifyMethod)

	zone := ui.Column(c).Grow(1).FillHeight()
	zone.Children(func() {
		if len(files) == 0 {
			ui.Column(c).Fill().Center().Gap(8).Children(func() {
				ui.Text(c, "📂").FontSize(40)
				ui.Text(c, "暂无文件").FontSize(15).TextColor(t.Text)
				ui.Text(c, "拖拽文件到此处，或右键添加").FontSize(12).TextColor(t.TextMuted)
			})
			return
		}
		ui.Scroll(c).Grow(1).Padding(8).Children(func() {
			if len(pinned) > 0 {
				ui.Text(c, "📌 置顶").FontSize(11).TextColor(t.TextMuted).Padding(4, 6)
				a.tileGrid(c, &a.Launcher.pinnedGrid, pinned)
			}
			if a.State.ClassifyMethod == model.ClassifyNone {
				a.tileGrid(c, &a.Launcher.grid, rest)
				return
			}
			for _, g := range groups {
				ui.Text(c, g.Label).FontSize(11).TextColor(t.TextMuted).Padding(8, 6, 4, 6)
				a.tileGrid(c, a.groupGrid(g.Key), g.Files)
			}
		})
	})
	if files := zone.DroppedFiles(); len(files) > 0 {
		a.dropFiles(files, a.State.CurrentCategory)
	}
	zone.ContextMenu(func(m *ui.Menu) {
		a.launcherMenu(c, m)
	})
}

// tileGrid draws one row-wrapped group of tiles. Tile width follows the
// icon size setting; the grid virtualizes, so only visible tiles are built.
func (a *App) tileGrid(c *ui.Context, state *ui.GridState, files []model.FileInfo) {
	if len(files) == 0 {
		return
	}
	icon := float32(a.Settings.Appearance.IconSize)
	ui.GridView(c, state, len(files), icon+40, icon+46, func(i int) {
		a.tile(c, files[i], icon)
	}).Gap(4).Padding(2)
}

// groupGrid keeps one grid state per category and classification bucket, so
// switching back to a grouped category lays it out from a known width.
func (a *App) groupGrid(key string) *ui.GridState {
	if a.Launcher.groupGrids == nil {
		a.Launcher.groupGrids = map[string]*ui.GridState{}
	}
	id := a.State.CurrentCategory + "\x00" + key
	state := a.Launcher.groupGrids[id]
	if state == nil {
		state = &ui.GridState{}
		a.Launcher.groupGrids[id] = state
	}
	return state
}

// resetLauncherScroll puts every category grid back at its first row. The
// states are reused for layout stability; the old offset must not leak into
// another category's, shorter list.
func (a *App) resetLauncherScroll() {
	a.Launcher.grid.ScrollTo(0, ui.Start)
	a.Launcher.pinnedGrid.ScrollTo(0, ui.Start)
	for _, state := range a.Launcher.groupGrids {
		state.ScrollTo(0, ui.Start)
	}
}

func (a *App) tile(c *ui.Context, f model.FileInfo, icon float32) {
	t := c.Theme()
	missing := !f.Exists
	cell := ui.Column(c).Key(f.ID).Padding(6).Gap(4).AlignItems(ui.Center).Radius(8).
		Drag(&tileRef{category: derefString(f.Category), id: f.ID, name: f.DisplayName})
	if cell.Dragging() {
		cell.Opacity(0.4)
	}
	if missing {
		cell.Opacity(0.45)
	}
	if cell.Hovered() {
		cell.Background(t.SurfaceHover)
	}
	cell.Children(func() {
		if b := a.Icons.bitmap(f.Path, int(icon)); b != nil {
			ui.Image(c, b).Size(icon, icon).Fit(ui.Contain)
		} else {
			// Reserve the bitmap's box while the icon loads, so the label
			// does not shift when the emoji is replaced by the image.
			ui.Column(c).Size(icon, icon).Center().Children(func() {
				ui.Text(c, displayIcon(f)).FontSize(icon * 0.8).TextAlign(ui.Center)
			})
		}
		if a.Settings.Appearance.ShowFileName {
			name := f.DisplayName
			if name == "" {
				name = fsx.DisplayName(f.Name)
			}
			ui.Text(c, name).FontSize(11).TextColor(t.Text).
				MaxLines(2).TextAlign(ui.Center).FixedLineHeight(14)
		}
	})
	if cell.DoubleClicked() {
		a.openFile(f)
	}
	cell.ContextMenu(func(m *ui.Menu) {
		a.fileMenu(c, m, f)
	})
}

// tileRef is what a launcher tile drags: enough to move it to another category.
type tileRef struct {
	category string
	id       string
	name     string
}

// fileMenu is the right-click menu of one launcher tile.
func (a *App) fileMenu(c *ui.Context, m *ui.Menu, f model.FileInfo) {
	category := derefString(f.Category)
	if m.Item("打开").Chosen() {
		a.openFile(f)
	}
	if m.Item("窗口打开").Chosen() {
		a.openLocation(f.Path)
	}
	if m.Item("在终端打开").Chosen() {
		a.openTerminal(f.Path)
	}
	if m.Item("复制路径").Chosen() {
		c.WriteClipboardThen(f.Path, func(err error) {
			if err == nil {
				a.toast("已复制路径", "success")
			}
		})
	}
	if m.Item("打开方式").Chosen() {
		a.openWith(f.Path)
	}
	if m.Item("编辑信息").Chosen() {
		a.editFileInfo(category, f.ID)
	}
	if m.Item("置顶").Checked(f.IsPinned != nil && *f.IsPinned).Chosen() {
		a.TogglePin(category, f.ID)
	}
	m.Separator()
	m.Submenu("复制到", func(m *ui.Menu) {
		for _, cat := range a.Categories {
			if cat.ID == category {
				continue
			}
			if m.Item(cat.Name).ID(cat.ID).Chosen() {
				a.CopyFileToCategory(category, f.ID, cat.ID)
			}
		}
	})
	if a.State.CurrentCategory == model.CategoryAllFiles {
		if m.Item("定位到对应分类").Chosen() {
			a.SetCategory(category)
		}
	}
	m.Separator()
	if m.Item("删除").Danger().Chosen() {
		a.RemoveFile(category, f.ID)
	}
}

// launcherMenu is the right-click menu of the empty grid area.
func (a *App) launcherMenu(c *ui.Context, m *ui.Menu) {
	m.Submenu("排序方式", func(m *ui.Menu) {
		for _, s := range []struct{ id, label string }{
			{model.SortByName, "按名称排序"},
			{model.SortByOpenCount, "按打开次数排序"},
			{model.SortByCreatedAt, "按添加时间排序"},
		} {
			if m.Item(s.label).Radio(a.State.SortMethod == s.id).Chosen() {
				a.State.SortMethod = s.id
				a.markDirty(dirtyFlags{state: true})
			}
		}
		m.Separator()
		if m.Item("升序").Radio(a.State.SortOrder == model.OrderAsc).Chosen() {
			a.State.SortOrder = model.OrderAsc
			a.markDirty(dirtyFlags{state: true})
		}
		if m.Item("降序").Radio(a.State.SortOrder == model.OrderDesc).Chosen() {
			a.State.SortOrder = model.OrderDesc
			a.markDirty(dirtyFlags{state: true})
		}
	})
	m.Submenu("分类方式", func(m *ui.Menu) {
		for _, s := range []struct{ id, label string }{
			{model.ClassifyNone, "不分类"},
			{model.ClassifyType, "按文件类型分类"},
			{model.ClassifyLetter, "按首字母分类"},
		} {
			if m.Item(s.label).Radio(a.State.ClassifyMethod == s.id).Chosen() {
				a.State.ClassifyMethod = s.id
				a.markDirty(dirtyFlags{state: true})
			}
		}
	})
	m.Submenu("显示", func(m *ui.Menu) {
		if m.Item("图标视图").Radio(a.Settings.Appearance.ItemLayout == "tile").Chosen() {
			a.Settings.Appearance.ItemLayout = "tile"
			a.SaveSettings()
		}
		if m.Item("列表视图").Radio(a.Settings.Appearance.ItemLayout == "list").Chosen() {
			a.Settings.Appearance.ItemLayout = "list"
			a.SaveSettings()
		}
		m.Separator()
		if m.Item("显示文件名").Checked(a.Settings.Appearance.ShowFileName).Chosen() {
			a.Settings.Appearance.ShowFileName = !a.Settings.Appearance.ShowFileName
			a.SaveSettings()
		}
	})
	m.Separator()
	if m.Item("添加分类…").Chosen() {
		a.addCategoryDialog()
	}
	if m.Item("刷新开始菜单").Chosen() {
		a.RefreshStartMenu(scanStartMenu)
	}
	m.Separator()
	if m.Item("从 OopsLauncher 导入…").Chosen() {
		a.openImportDialog(false)
	}
}

// searchOverlay is the cross-category search.
func (a *App) searchOverlay(c *ui.Context) {
	t := c.Theme()
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.35)).Modal().Padding(60, 0, 0, 0).AlignItems(ui.Center)
		back.Children(func() {
			panel := ui.Column(c).Width(560).MaxHeightPercent(70).Radius(12).
				Background(t.Background).Border(1, t.Border).Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.25))
			panel.Children(func() {
				ui.Row(c).Padding(12, 14).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, searchIcon).FontSize(16).TextColor(t.TextMuted)
					field := ui.SearchField(c, &a.Search.query).Bind(&a.Search.input).
						Grow(1).Placeholder("搜索全部文件").Label("搜索")
					if field.Changed() {
						a.runSearch()
					}
				})
				ui.Divider(c)
				a.Search.list.Key = func(i int) any { return a.Search.results[i].Path }
				a.Search.list.Label = func(i int) string { return a.Search.results[i].DisplayName }
				a.Search.list.Selected = &a.Search.chosen
				a.Search.list.KeepAccent = true
				list := ui.List(c, &a.Search.list, len(a.Search.results), func(i int) {
					a.searchRow(c, i)
				}).Grow(1).Padding(6)
				if list.Submitted() {
					a.openSearchResult()
				}
				if len(a.Search.results) == 0 {
					ui.Text(c, "无匹配结果").Padding(16).TextColor(t.TextMuted).FontSize(12)
				}
			})
			if panel.PressedOutside() || panel.OverlayShortcut(0, ui.KeyEscape) {
				a.closeSearch()
			}
		})
	})
}

func (a *App) searchRow(c *ui.Context, i int) {
	t := c.Theme()
	f := a.Search.results[i]
	ui.Row(c).Padding(8, 10).Gap(10).AlignItems(ui.Center).Radius(6).Children(func() {
		ui.Text(c, displayIcon(f)).FontSize(16)
		ui.Column(c).Grow(1).Gap(1).Children(func() {
			ui.Text(c, f.DisplayName).FontSize(13).SingleLine()
			ui.Text(c, f.Path).FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
		ui.Text(c, a.CategoryName(derefString(f.Category))).FontSize(11).TextColor(t.TextMuted)
	})
}

// fileInfoDialog edits the name, notes and arguments of one entry.
func (a *App) fileInfoDialog(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.FileInfo.open, func() {
		panel := ui.Column(c).Width(420).Padding(20).Gap(12).Radius(12).Background(t.Background)
		panel.Children(func() {
			ui.Text(c, "编辑信息").Bold().FontSize(15)
			ui.Text(c, "名称").FontSize(12).TextColor(t.TextMuted)
			ui.TextInput(c, &a.FileInfo.name).Label("名称")
			ui.Text(c, "启动参数").FontSize(12).TextColor(t.TextMuted)
			ui.TextInput(c, &a.FileInfo.args).Label("启动参数").Placeholder("留空表示无参数")
			ui.Text(c, "备注").FontSize(12).TextColor(t.TextMuted)
			ui.TextArea(c, &a.FileInfo.notes).Label("备注").Height(80)
			ui.Checkbox(c, &a.FileInfo.pinned, "置顶")
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Clicked() {
					a.FileInfo.open = false
				}
				if ui.PrimaryButton(c, "保存").Clicked() {
					a.saveFileInfo()
				}
			})
		})
	})
}

// updateDialog shows a found update and its download progress.
func (a *App) updateDialog(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.Update.open, func() {
		panel := ui.Column(c).Width(420).Padding(20).Gap(12).Radius(12).Background(t.Background)
		panel.Children(func() {
			ui.Text(c, "发现新版本").Bold().FontSize(15)
			ui.Text(c, "v"+a.Update.version).FontSize(13).TextColor(t.Accent)
			if a.Update.notes != "" {
				ui.Scroll(c).MaxHeight(160).Children(func() {
					ui.Text(c, a.Update.notes).FontSize(12).TextColor(t.TextMuted)
				})
			}
			switch a.Update.phase {
			case updateDownloading:
				ui.Progress(c, a.Update.progress)
				ui.Text(c, a.Update.status).FontSize(12).TextColor(t.TextMuted)
			case updateError:
				ui.Text(c, a.Update.status).FontSize(12).TextColor(t.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if a.Update.phase != updateDownloading {
					if ui.Button(c, "稍后").Clicked() {
						a.Update.open = false
					}
				}
				if a.Update.phase == updateConfirm {
					if ui.PrimaryButton(c, "下载并安装").Clicked() {
						a.downloadUpdate()
					}
				}
			})
		})
		if a.Update.phase == updateDownloading && panel.Dismissed() {
			a.Update.open = true
		}
	})
}
