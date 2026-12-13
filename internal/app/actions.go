package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/object-1ve/GoLauncher/internal/fsx"
	"github.com/object-1ve/GoLauncher/internal/model"
	"github.com/object-1ve/GoLauncher/internal/store"
	"github.com/object-1ve/GoLauncher/internal/win"
)

var (
	searchIcon   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>`))
	minimizeIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M5 12h14"/></svg>`))
	maximizeIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"><rect x="5" y="5" width="14" height="14" rx="2"/></svg>`))
)

// scanStartMenu is the Start-menu scan, indirected so the state does not
// import the Windows package at build time on other platforms.
var scanStartMenu = win.ScanStartMenuPrograms

func nowMillis() int64 { return time.Now().UnixMilli() }

// ------------------------------------------------------------------ actions

func (a *App) openSearch() {
	a.Search.open = true
	a.Search.query = ""
	a.Search.results = nil
	a.Search.chosen = -1
	a.Search.input.Focus(nil)
}

func (a *App) closeSearch() {
	a.Search.open = false
	a.Search.query = ""
	a.Search.results = nil
}

func (a *App) runSearch() {
	q := strings.ToLower(strings.TrimSpace(a.Search.query))
	a.Search.results = a.Search.results[:0]
	if q == "" {
		a.Search.chosen = -1
		return
	}
	for _, f := range a.AllFiles() {
		if strings.Contains(strings.ToLower(f.DisplayName), q) ||
			strings.Contains(strings.ToLower(f.Path), q) {
			a.Search.results = append(a.Search.results, f)
		}
	}
	a.Search.chosen = -1
	if len(a.Search.results) > 0 {
		a.Search.chosen = 0
	}
}

func (a *App) openSearchResult() {
	if a.Search.chosen < 0 || a.Search.chosen >= len(a.Search.results) {
		return
	}
	f := a.Search.results[a.Search.chosen]
	a.closeSearch()
	a.openFile(f)
}

func (a *App) openFile(f model.FileInfo) {
	path, args := f.Path, derefString(f.Args)
	go func() {
		if err := win.OpenPath(path, args); err != nil {
			mygo.RunOnMain(func() { a.toast("启动失败: "+err.Error(), "error") })
			return
		}
		_ = a.Store.IncrementOpenCount(path)
		mygo.RunOnMain(func() {
			category := derefString(f.Category)
			a.UpdateFile(category, f.ID, func(e *model.FileInfo) {
				count := derefInt64(e.OpenCount) + 1
				e.OpenCount = &count
				e.LastOpened = new(nowMillis())
			})
			if a.Settings.General.HideAfterLaunch && a.Win != nil {
				a.Win.Hide()
			}
		})
	}()
}

func (a *App) openPath(path, args string) {
	go func() {
		if err := win.OpenPath(path, args); err != nil {
			mygo.RunOnMain(func() { a.toast("打开失败: "+err.Error(), "error") })
		}
	}()
}

func (a *App) openLocation(path string) {
	go func() {
		if err := win.OpenFileLocation(path); err != nil {
			mygo.RunOnMain(func() { a.toast(err.Error(), "error") })
		}
	}()
}

func (a *App) openWith(path string) {
	go func() {
		if err := win.OpenWithDialog(path); err != nil {
			mygo.RunOnMain(func() { a.toast(err.Error(), "error") })
		}
	}()
}

func (a *App) openTerminal(path string) {
	go func() {
		if err := win.OpenTerminal(path); err != nil {
			mygo.RunOnMain(func() { a.toast(err.Error(), "error") })
		}
	}()
}

// dropFiles adds dropped paths to a category, falling back to the first user
// category for the special ones.
func (a *App) dropFiles(paths []string, target string) {
	switch target {
	case model.CategoryAllFiles, model.CategoryFileExplorer, model.CategoryStartMenu:
		target = a.DefaultCategory()
	}
	if len(a.Categories) == 0 {
		a.toast("请先创建一个分类再添加文件", "warning")
		return
	}
	go func() {
		var added, existing, failed int
		for _, p := range paths {
			info, err := buildFileInfo(p)
			if err != nil {
				failed++
				continue
			}
			mygo.RunOnMain(func() {
				if a.HasFile(target, info.Path, derefString(info.Args)) {
					existing++
					return
				}
				cat := target
				info.Category = &cat
				info.ID = fsx.GenerateID()
				if info.Icon == "" {
					info.Icon = emojiFor(info)
				}
				a.Files[target] = append(a.Files[target], info)
				a.markDirty(dirtyFlags{files: true})
				added++
			})
		}
		mygo.RunOnMain(func() {
			switch {
			case added > 0:
				a.toast(fmt.Sprintf("已添加 %d 个文件", added), "success")
			case failed > 0:
				a.toast(fmt.Sprintf("%d 个文件添加失败", failed), "error")
			case existing > 0:
				a.toast("当前分类已存在此文件", "warning")
			}
			a.redraw()
		})
	}()
}

func (a *App) editFileInfo(category, id string) {
	f, ok := a.FindFile(category, id)
	if !ok {
		return
	}
	a.FileInfo = fileInfoState{
		open:     true,
		category: category,
		id:       id,
		name:     f.DisplayName,
		notes:    derefString(f.Notes),
		args:     derefString(f.Args),
		pinned:   f.IsPinned != nil && *f.IsPinned,
	}
}

func (a *App) saveFileInfo() {
	s := a.FileInfo
	a.FileInfo.open = false
	if s.category == "" || s.id == "" {
		return
	}
	a.UpdateFile(s.category, s.id, func(f *model.FileInfo) {
		if s.name != "" {
			f.DisplayName = s.name
		}
		if s.notes != "" {
			f.Notes = new(s.notes)
		} else {
			f.Notes = nil
		}
		if s.args != "" {
			f.Args = new(s.args)
		} else {
			f.Args = nil
		}
		pinned := s.pinned
		f.IsPinned = &pinned
	})
}

func (a *App) addCategoryDialog() {
	a.SettingsUI.asking = true
	a.SettingsUI.askInSettings = false
	a.SettingsUI.askKind = "category"
	a.SettingsUI.askText = ""
}

// openImportDialog offers to merge the categories and files of the Tauri
// OopsLauncher, whose database this app can read directly.
func (a *App) openImportDialog(inSettings bool) {
	source, ok := store.OopsLauncherDBPath()
	if !ok {
		a.toast("未找到 OopsLauncher 数据库", "warning")
		return
	}
	a.SettingsUI.asking = true
	a.SettingsUI.askInSettings = inSettings
	a.SettingsUI.askKind = "import"
	a.SettingsUI.askText = source
}

func (a *App) importOopsLauncher(source string) {
	a.Flush()
	result, err := a.Store.ImportOopsLauncher(source)
	if err != nil {
		a.toast("导入失败: "+err.Error(), "error")
		return
	}
	a.Categories = loadCategories(a.Store)
	a.Files = loadFiles(a.Store, a.Categories)
	a.CheckExistence()
	a.redraw()
	if result.Categories == 0 && result.Files == 0 {
		a.toast("没有可导入的新数据", "warning")
		return
	}
	a.toast(fmt.Sprintf("已导入 %d 个分类、%d 个文件", result.Categories, result.Files), "success")
}

func (a *App) renameCategory(id string) {
	a.SettingsUI.asking = true
	a.SettingsUI.askInSettings = false
	a.SettingsUI.askKind = "rename"
	a.SettingsUI.askID = id
	a.SettingsUI.askText = a.CategoryName(id)
}

// ---------------------------------------------------------- settings window

type settingsState struct {
	tab           int
	asking        bool
	askInSettings bool
	askKind       string
	askID         string
	askText       string
	record        string // shortcut key being recorded
}

// openSettings shows the settings window, creating it the first time.
func (a *App) openSettings() {
	if a.SettingsWin == nil {
		a.SettingsWin = mygo.NewWindow(mygo.WindowOptions{
			Title:           "设置",
			Width:           650,
			Height:          550,
			DisableResize:   true,
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  40,
			BackgroundColor: "light-dark(#f5f5f7, #1c1c1e)",
			Content:         ui.View(a.settingsView),
		})
		a.SettingsWin.OnClose(func(e *mygo.CloseEvent) {
			e.PreventDefault()
			a.SettingsWin.Hide()
		})
		mygo.RunOnMain(func() { win.RemoveSystemMenu(a.SettingsWin.NativeHandle()) })
	}
	a.SettingsWin.Show()
	a.SettingsWin.Focus()
}

func (a *App) settingsView(c *ui.Context) {
	t := c.Theme()
	if a.Settings.Appearance.Theme == "light" || a.Settings.Appearance.Theme == "dark" {
		c.SetTheme(a.theme())
		t = a.theme()
	}
	c.Root().Background(t.Background)
	bar := c.TitleBar()
	ui.Column(c).Fill().Children(func() {
		row := ui.Row(c).Height(max(bar.Height, 36)).Padding(0, bar.Right+8, 0, bar.Left+12).
			AlignItems(ui.Center).Gap(8).DragWindow().Background(t.Surface)
		row.Children(func() {
			ui.Text(c, "设置").Bold().FontSize(13)
			ui.Spacer(c)
			if ui.Button(c, "✕").Width(34).Clicked() {
				a.SettingsWin.Hide()
			}
		})
		ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Width(150).FillHeight().Background(t.Surface).
				BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Padding(8, 6).Gap(2).Children(func() {
				for i, label := range []string{"常规", "外观", "快捷键", "关于"} {
					idx := i
					item := ui.Row(c).Key(label).Padding(8, 10).Radius(6)
					if a.SettingsUI.tab == idx {
						item.Background(t.Accent)
					}
					item.Children(func() {
						text := t.Text
						if a.SettingsUI.tab == idx {
							text = t.AccentText
						}
						ui.Text(c, label).FontSize(13).TextColor(text)
					})
					if item.Clicked() {
						a.SettingsUI.tab = idx
					}
				}
			})
			ui.Scroll(c).Grow(1).Padding(16).Children(func() {
				switch a.SettingsUI.tab {
				case 0:
					a.generalSettings(c)
				case 1:
					a.appearanceSettings(c)
				case 2:
					a.shortcutSettings(c)
				default:
					a.aboutSettings(c)
				}
			})
		})
	})
	a.askDialog(c, true)
}

func (a *App) generalSettings(c *ui.Context) {
	t := c.Theme()
	g := &a.Settings.General
	ui.Text(c, "常规设置").Bold().FontSize(16)
	ui.Text(c, "配置应用的基础行为与系统集成").FontSize(12).TextColor(t.TextMuted).Padding(2, 0, 12, 0)
	card := ui.Column(c).Gap(2).Padding(12).Radius(10).Background(t.Surface).Border(1, t.Border)
	card.Children(func() {
		a.settingRow(c, "开机自启动", "登录 Windows 时自动启动 GoLauncher", func() {
			if ui.Switch(c, &g.AutoStart).Changed() {
				a.syncAutostart()
			}
		})
		a.settingRow(c, "开机静默启动", "启动后最小化到系统托盘，不显示主窗口", func() {
			if ui.Switch(c, &g.AutoStartMinimized).Disabled(!g.AutoStart).Changed() {
				a.syncAutostart()
			}
		})
		a.settingRow(c, "最小化到托盘", "关闭窗口时隐藏到系统托盘而不是退出", func() {
			if ui.Switch(c, &g.MinimizeToTray).Changed() {
				a.SaveSettings()
			}
		})
		a.settingRow(c, "隐藏任务栏图标", "不在任务栏显示窗口按钮", func() {
			if ui.Switch(c, &g.HideTaskbar).Changed() {
				a.SaveSettings()
			}
		})
		a.settingRow(c, "启动后隐藏", "启动文件后自动隐藏主窗口", func() {
			if ui.Switch(c, &g.HideAfterLaunch).Changed() {
				a.SaveSettings()
			}
		})
	})
	ui.Text(c, "数据迁移").Bold().FontSize(14).Padding(8, 0, 4, 0)
	ui.Text(c, "从旧版 OopsLauncher 导入分类与文件").FontSize(11).TextColor(t.TextMuted).Padding(0, 0, 6, 0)
	migration := ui.Column(c).Gap(2).Padding(12).Radius(10).Background(t.Surface).Border(1, t.Border)
	migration.Children(func() {
		a.settingRow(c, "从 OopsLauncher 导入", "将旧版分类及分类中的文件合并到当前数据", func() {
			if ui.Button(c, "导入").Clicked() {
				a.openImportDialog(true)
			}
		})
	})
}

func (a *App) appearanceSettings(c *ui.Context) {
	t := c.Theme()
	ap := &a.Settings.Appearance
	ui.Text(c, "外观设置").Bold().FontSize(16)
	ui.Text(c, "自定义应用的外观与主题").FontSize(12).TextColor(t.TextMuted).Padding(2, 0, 12, 0)
	card := ui.Column(c).Gap(10).Padding(12).Radius(10).Background(t.Surface).Border(1, t.Border)
	card.Children(func() {
		ui.Text(c, "主题").FontSize(12).TextColor(t.TextMuted)
		theme := 0
		switch ap.Theme {
		case "dark":
			theme = 1
		case "system":
			theme = 2
		}
		if ui.Segmented(c, &theme, "浅色", "深色", "跟随系统").Changed() {
			ap.Theme = []string{"light", "dark", "system"}[theme]
			a.SaveSettings()
		}
		ui.Text(c, "布局").FontSize(12).TextColor(t.TextMuted)
		layout := 0
		if ap.ItemLayout == "list" {
			layout = 1
		}
		if ui.Segmented(c, &layout, "图标", "列表").Changed() {
			ap.ItemLayout = []string{"tile", "list"}[layout]
			a.SaveSettings()
		}
		ui.Text(c, fmt.Sprintf("图标大小 %d", ap.IconSize)).FontSize(12).TextColor(t.TextMuted)
		size := float64(ap.IconSize)
		if ui.Slider(c, &size, 24, 128).Changed() {
			ap.IconSize = int(size)
			a.SaveSettings()
		}
		ui.Text(c, fmt.Sprintf("侧边栏宽度 %d", ap.SidebarWidth)).FontSize(12).TextColor(t.TextMuted)
		width := float64(ap.SidebarWidth)
		if ui.Slider(c, &width, 100, 320).Changed() {
			ap.SidebarWidth = int(width)
			a.SaveSettings()
		}
		ui.Text(c, fmt.Sprintf("窗口透明度 %.2f", ap.Transparency)).FontSize(12).TextColor(t.TextMuted)
		opacity := ap.Transparency
		if ui.Slider(c, &opacity, 0.1, 1).Changed() {
			ap.Transparency = opacity
			a.SaveSettings()
		}
		a.settingRow(c, "显示文件名", "在图标下方显示文件名称", func() {
			if ui.Switch(c, &ap.ShowFileName).Changed() {
				a.SaveSettings()
			}
		})
	})
}

func (a *App) shortcutSettings(c *ui.Context) {
	t := c.Theme()
	s := &a.Settings.Shortcuts
	ui.Text(c, "快捷键设置").Bold().FontSize(16)
	ui.Text(c, "点击快捷键框后按下键盘组合键进行设置").FontSize(12).TextColor(t.TextMuted).Padding(2, 0, 12, 0)
	card := ui.Column(c).Gap(6).Padding(12).Radius(10).Background(t.Surface).Border(1, t.Border)
	card.Children(func() {
		for _, def := range []struct{ key, label, desc string }{
			{"showHide", "显示/隐藏窗口", "全局切换主窗口显示"},
			{"copyTime", "复制当前时间", "把时间复制到剪贴板"},
			{"testNotification", "通知测试", "发送一条测试通知"},
		} {
			key := def.key
			current := shortcutValue(s, key)
			label := current
			if current == "" {
				label = "未设置"
			}
			if a.SettingsUI.record == key {
				label = "按下组合键，Esc 取消"
			}
			ui.Row(c).Key(key).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).Gap(1).Children(func() {
					ui.Text(c, def.label).FontSize(13)
					ui.Text(c, def.desc).FontSize(11).TextColor(t.TextMuted)
				})
				if ui.Button(c, label).Width(180).Clicked() {
					a.SettingsUI.record = key
				}
				if ui.Button(c, "清除").Clicked() {
					setShortcutValue(s, key, "")
					a.applyShortcuts()
					a.SaveSettings()
				}
			})
		}
	})
	if a.SettingsUI.record != "" {
		ui.Box(c).Fill().IgnoreInput(true).HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind != ui.InputKeyDown {
				return false
			}
			if ev.Key == ui.KeyEscape {
				a.SettingsUI.record = ""
				return true
			}
			if name := keyName(ev.Key); name != "" && !isModifierKey(ev.Key) {
				setShortcutValue(&a.Settings.Shortcuts, a.SettingsUI.record, formatShortcut(ev.Mods, ev.Key))
				a.SettingsUI.record = ""
				a.applyShortcuts()
				a.SaveSettings()
				return true
			}
			return true
		})
	}
}

func isModifierKey(k ui.Key) bool {
	switch k {
	case ui.KeyUnknown, ui.KeyContextMenu:
		return true
	}
	return false
}

func (a *App) aboutSettings(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Gap(8).Children(func() {
		if a.Logo != nil {
			ui.Image(c, a.Logo).Size(88, 88).Fit(ui.Contain).Radius(22)
		}
		ui.Text(c, "GoLauncher").Bold().FontSize(20)
		ui.Text(c, "版本 "+mygo.App.Version()).FontSize(13).TextColor(t.TextMuted)
		ui.Text(c, "一个极简、高效的启动器，用 Go 与 MyGo 重写").FontSize(13)
		ui.Text(c, "MyGo "+mygo.Version).FontSize(11).TextColor(t.TextMuted)
		if ui.Button(c, "检查更新").Clicked() {
			a.checkUpdate(true)
		}
		if ui.Button(c, "打开 GitHub 仓库").Clicked() {
			mygo.Shell.OpenExternal("https://github.com/object-1ve/GoLauncher")
		}
	})
}

func (a *App) settingRow(c *ui.Context, name, hint string, control func()) {
	t := c.Theme()
	ui.Row(c).Gap(12).AlignItems(ui.Center).Padding(6, 0).Children(func() {
		ui.Column(c).Grow(1).Gap(1).Children(func() {
			ui.Text(c, name).FontSize(13)
			ui.Text(c, hint).FontSize(11).TextColor(t.TextMuted)
		})
		control()
	})
}

func (a *App) askDialog(c *ui.Context, inSettings bool) {
	if a.SettingsUI.askInSettings != inSettings {
		return
	}
	t := c.Theme()
	ui.Modal(c, &a.SettingsUI.asking, func() {
		panel := ui.Column(c).Width(430).Padding(20).Gap(12).Radius(12).Background(t.Background)
		panel.Children(func() {
			if a.SettingsUI.askKind == "import" {
				ui.Text(c, "从 OopsLauncher 导入").Bold().FontSize(15)
				ui.Text(c, "将导入以下数据库中的分类和分类中的文件：").FontSize(12)
				ui.Text(c, a.SettingsUI.askText).FontSize(11).TextColor(t.TextMuted)
				ui.Text(c, "现有数据不会被删除；重复导入会跳过已有分类和文件。开始菜单可在导入后重新扫描。").FontSize(12).TextColor(t.TextMuted)
			} else {
				title := "添加分类"
				if a.SettingsUI.askKind == "rename" {
					title = "重命名分类"
				}
				ui.Text(c, title).Bold().FontSize(15)
				if ui.TextInput(c, &a.SettingsUI.askText).AutoFocus().Label(title).Submitted() {
					a.confirmAsk()
				}
			}
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c, "取消").Clicked() {
					a.SettingsUI.asking = false
				}
				confirmLabel := "确定"
				if a.SettingsUI.askKind == "import" {
					confirmLabel = "导入"
				}
				if ui.PrimaryButton(c, confirmLabel).Clicked() {
					a.confirmAsk()
				}
			})
		})
	})
}

func (a *App) confirmAsk() {
	s := a.SettingsUI
	a.SettingsUI.asking = false
	if s.askKind == "import" {
		a.importOopsLauncher(s.askText)
		return
	}
	name := strings.TrimSpace(s.askText)
	if name == "" {
		return
	}
	if s.askKind == "rename" {
		a.RenameCategory(s.askID, name)
		return
	}
	a.AddCategory(name)
}

func shortcutValue(s *model.ShortcutSettings, key string) string {
	switch key {
	case "showHide":
		return s.ShowHide
	case "copyTime":
		return s.CopyTime
	case "testNotification":
		return s.TestNotification
	}
	return ""
}

func setShortcutValue(s *model.ShortcutSettings, key, value string) {
	switch key {
	case "showHide":
		s.ShowHide = value
	case "copyTime":
		s.CopyTime = value
	case "testNotification":
		s.TestNotification = value
	}
}

// formatShortcut writes a recorded combination the way mygo's accelerator
// parser reads it: modifiers in a fixed order, then the key.
func formatShortcut(mods ui.Modifiers, key ui.Key) string {
	var parts []string
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, "Meta")
	}
	parts = append(parts, keyName(key))
	return strings.Join(parts, "+")
}

func keyName(key ui.Key) string {
	switch key {
	case ui.KeySpace:
		return "Space"
	case ui.KeyEnter:
		return "Enter"
	case ui.KeyTab:
		return "Tab"
	case ui.KeyBackspace:
		return "Backspace"
	case ui.KeyDelete:
		return "Delete"
	case ui.KeyInsert:
		return "Insert"
	case ui.KeyHome:
		return "Home"
	case ui.KeyEnd:
		return "End"
	case ui.KeyPageUp:
		return "PageUp"
	case ui.KeyPageDown:
		return "PageDown"
	case ui.KeyLeft:
		return "Left"
	case ui.KeyRight:
		return "Right"
	case ui.KeyUp:
		return "Up"
	case ui.KeyDown:
		return "Down"
	}
	if key >= ui.KeyF1 && key <= ui.KeyF10 {
		return fmt.Sprintf("F%d", int(key-ui.KeyF1)+1)
	}
	if key >= ui.KeyA && key <= ui.KeyZ {
		return string(rune('A' + int(key-ui.KeyA)))
	}
	if key >= ui.Key0 && key <= ui.Key9 {
		return string(rune('0' + int(key-ui.Key0)))
	}
	return ""
}

// ------------------------------------------------------------------ desktop

// syncAutostart registers or removes the logon task to match the settings.
func (a *App) syncAutostart() {
	g := a.Settings.General
	var args []string
	if g.AutoStartMinimized {
		args = []string{"--minimized"}
	}
	go func() {
		var err error
		if g.AutoStart {
			err = win.AutostartEnable(args)
		} else if win.AutostartEnabled() {
			err = win.AutostartDisable()
		}
		mygo.RunOnMain(func() {
			if err != nil {
				a.toast(err.Error(), "error")
			}
			a.SaveSettings()
		})
	}()
}

// applyShortcuts re-registers the three global shortcuts from the settings.
func (a *App) applyShortcuts() {
	mygo.GlobalShortcut.UnregisterAll()
	s := a.Settings.Shortcuts
	for _, def := range []struct {
		acc string
		fn  func()
	}{
		{s.ShowHide, a.toggleVisible},
		{s.CopyTime, a.copyTime},
		{s.TestNotification, a.testNotification},
	} {
		if def.acc == "" {
			continue
		}
		if err := mygo.GlobalShortcut.Register(def.acc, def.fn); err != nil {
			a.notify("快捷键冲突", def.acc+" 已被其他程序占用")
		}
	}
}

func (a *App) toggleVisible() {
	if a.Win == nil {
		return
	}
	if a.Win.IsVisible() && !a.Win.IsMinimized() {
		a.Win.Hide()
		if a.SettingsWin != nil && a.SettingsWin.IsVisible() {
			a.SettingsWin.Hide()
		}
		return
	}
	a.showMain()
}

func (a *App) showMain() {
	if a.Win == nil {
		return
	}
	if a.Win.IsMinimized() {
		a.Win.Restore()
	}
	a.Win.Show()
	a.Win.Focus()
	if a.SettingsWin != nil && a.SettingsWin.IsVisible() {
		a.SettingsWin.Show()
	}
}

func (a *App) copyTime() {
	stamp := time.Now().Format("2006-01-02_15-04-05")
	mygo.Clipboard.WriteText(stamp)
	a.notify("已复制时间", stamp)
}

func (a *App) testNotification() {
	a.notify("GoLauncher 通知测试", "触发时间："+time.Now().Format("2006-01-02 15:04:05"))
}

func (a *App) notify(title, body string) {
	if err := mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body}).Show(); err != nil {
		a.toast("发送通知失败: "+err.Error(), "error")
	}
}

// ------------------------------------------------------------------ updates

type updateState struct {
	open     bool
	phase    int
	version  string
	notes    string
	progress float64
	status   string
	once     string
	update   *mygo.Update
}

const (
	updateConfirm = iota
	updateDownloading
	updateDone
	updateError
)

// checkUpdate asks MyGo for a newer build. manual skips the once-per-version
// reminder.
func (a *App) checkUpdate(manual bool) {
	if !mygo.Updater.Enabled() {
		if manual {
			a.toast("当前构建未启用自动更新", "warning")
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		up, err := mygo.Updater.Check(ctx)
		mygo.RunOnMain(func() {
			switch {
			case err != nil:
				if manual {
					a.toast("检查更新失败，请稍后重试", "error")
				}
			case up == nil:
				if manual {
					a.toast("当前已是最新版本", "success")
				}
			case !manual && up.Version == a.Update.once:
			default:
				a.Update = updateState{open: true, phase: updateConfirm, version: up.Version, notes: up.Notes, once: up.Version, update: up}
				a.redraw()
			}
		})
	}()
}

func (a *App) downloadUpdate() {
	up := a.Update.update
	if up == nil || a.Update.phase != updateConfirm {
		return
	}
	a.Update.phase = updateDownloading
	a.Update.progress = 0
	a.Update.status = "正在下载…"
	a.redraw()
	go func() {
		err := up.Install(context.Background(), func(downloaded, total int64) {
			mygo.RunOnMain(func() {
				if total > 0 {
					a.Update.progress = float64(downloaded) / float64(total)
					a.Update.status = fmt.Sprintf("正在下载 %s / %s", fsx.FormatSize(downloaded), fsx.FormatSize(total))
				}
				a.redraw()
			})
		})
		mygo.RunOnMain(func() {
			if err != nil {
				a.Update.phase = updateError
				a.Update.status = "更新失败: " + err.Error()
				a.redraw()
				return
			}
			a.Update.phase = updateDone
			a.Flush()
			mygo.App.Relaunch()
		})
	}()
}
