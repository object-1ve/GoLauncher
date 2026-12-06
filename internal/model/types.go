package model

import "encoding/json"

// FileInfo is one launcher entry or one directory entry. Pointer fields are
// nullable, matching the columns they come from.
type FileInfo struct {
	ID          string
	Name        string
	DisplayName string
	Path        string
	Size        int64
	Type        string // "directory", "exe", or the raw extension without dot
	Icon        string // data:image/png;base64,... or an emoji fallback or ""
	Content     *string
	Args        *string // shortcut command line, verbatim
	Category    *string
	OpenCount   *int64
	LastOpened  *int64
	CreatedAt   *int64 // unix millis
	ModifiedAt  *int64 // unix millis
	Notes       *string
	IsPinned    *bool

	DirSizeCalculated *bool
	IsReparsePoint    *bool

	// UI-only state, never persisted.
	Exists      bool
	Calculating bool
}

// Category is a sidebar category.
type Category struct {
	ID        string
	ParentID  *string
	Name      string
	Icon      *string
	SortOrder int32
}

// Favorite is a pinned path, independent of the launcher entries.
type Favorite struct {
	ID        int64
	Name      string
	Path      string
	SortOrder int32
	OpenCount int64
}

// LauncherState is the UI state the old app persisted next to the database.
type LauncherState struct {
	CurrentCategory string
	SortMethod      string // "name" | "openCount" | "created_at"
	SortOrder       string // "asc" | "desc"
	ClassifyMethod  string // "none" | "type" | "letter"
	ExplorerPath    *string
}

// Settings mirrors the JSON the old app wrote, so an existing settings.json keeps working.
type Settings struct {
	General    GeneralSettings    `json:"general"`
	Appearance AppearanceSettings `json:"appearance"`
	Shortcuts  ShortcutSettings   `json:"shortcuts"`
}

type GeneralSettings struct {
	AutoStart          bool   `json:"autoStart"`
	AutoStartMinimized bool   `json:"autoStartMinimized"`
	MinimizeToTray     bool   `json:"minimizeToTray"`
	HideTaskbar        bool   `json:"hideTaskbar"`
	HideAfterLaunch    bool   `json:"hideAfterLaunch"`
	Language           string `json:"language"`
	RecentCount        int    `json:"recentCount"`
}

type AppearanceSettings struct {
	Theme        string    `json:"theme"`        // "light" | "dark" | "system"
	Transparency float64   `json:"transparency"` // 0.1..1
	ItemLayout   string    `json:"itemLayout"`   // "tile" | "list"
	IconSize     int       `json:"iconSize"`
	SidebarWidth int       `json:"sidebarWidth"`
	ShowFileName bool      `json:"showFileName"`
	CSS          CSSColors `json:"css"`
}

type CSSColors struct {
	PrimaryColor    string `json:"primaryColor"`
	SecondaryColor  string `json:"secondaryColor"`
	BackgroundColor string `json:"backgroundColor"`
	TextColor       string `json:"textColor"`
	BorderColor     string `json:"borderColor"`
	HoverColor      string `json:"hoverColor"`
	BorderRadius    string `json:"borderRadius"`
	ItemMargin      string `json:"itemMargin"`
	ItemPadding     string `json:"itemPadding"`
	FontSize        string `json:"fontSize"`
	LineHeight      string `json:"lineHeight"`
}

type ShortcutSettings struct {
	ShowHide         string `json:"showHide"`
	CopyTime         string `json:"copyTime"`
	TestNotification string `json:"testNotification"`
	NotificationIcon string `json:"notificationIcon"`
}

// Special category ids that are never user categories.
const (
	CategoryAllFiles      = "all_files"
	CategoryFileExplorer  = "file_explorer"
	CategoryStartMenu     = "start_menu"
	SortByName            = "name"
	SortByOpenCount       = "openCount"
	SortByCreatedAt       = "created_at"
	OrderAsc              = "asc"
	OrderDesc             = "desc"
	ClassifyNone          = "none"
	ClassifyType          = "type"
	ClassifyLetter        = "letter"
	DefaultIconSize       = 128
	LauncherStateFileName = "launcher_state.json"
	SettingsFileName      = "settings.json"
	DatabaseFileName      = "oopslauncher.db"
)

func DefaultSettings() Settings {
	return Settings{
		General: GeneralSettings{
			AutoStartMinimized: true,
			MinimizeToTray:     true,
			Language:           "zh-CN",
			RecentCount:        10,
		},
		Appearance: AppearanceSettings{
			Theme:        "light",
			Transparency: 1,
			ItemLayout:   "tile",
			IconSize:     48,
			SidebarWidth: 150,
			ShowFileName: true,
			CSS: CSSColors{
				PrimaryColor:    "#409EFF",
				SecondaryColor:  "#67C23A",
				BackgroundColor: "#F5F7FA",
				TextColor:       "#303133",
				BorderColor:     "#E4E7ED",
				HoverColor:      "#ECF5FF",
				BorderRadius:    "4px",
				ItemMargin:      "4px",
				ItemPadding:     "8px",
				FontSize:        "13px",
				LineHeight:      "1.4",
			},
		},
		Shortcuts: ShortcutSettings{
			ShowHide:         "Alt+Shift+Space",
			CopyTime:         "Alt+T",
			TestNotification: "Ctrl+Alt+N",
		},
	}
}

func DefaultLauncherState() LauncherState {
	return LauncherState{
		CurrentCategory: CategoryAllFiles,
		SortMethod:      SortByOpenCount,
		SortOrder:       OrderDesc,
		ClassifyMethod:  ClassifyNone,
	}
}

func SanitizeLauncherState(s LauncherState) LauncherState {
	if isBlank(s.CurrentCategory) {
		s.CurrentCategory = CategoryAllFiles
	}
	switch s.SortMethod {
	case SortByName, SortByOpenCount, SortByCreatedAt:
	default:
		s.SortMethod = SortByOpenCount
	}
	switch s.SortOrder {
	case OrderAsc, OrderDesc:
	default:
		s.SortOrder = OrderDesc
	}
	switch s.ClassifyMethod {
	case ClassifyNone, ClassifyType, ClassifyLetter:
	default:
		s.ClassifyMethod = ClassifyNone
	}
	return s
}

// ParseSettings decodes settings JSON, telling an absent numeric field from a
// zero one so `recentCount: 0` keeps its meaning while a missing key defaults.
func ParseSettings(data []byte) (Settings, error) {
	type rawGeneral struct {
		AutoStart          *bool   `json:"autoStart"`
		AutoStartMinimized *bool   `json:"autoStartMinimized"`
		MinimizeToTray     *bool   `json:"minimizeToTray"`
		HideTaskbar        *bool   `json:"hideTaskbar"`
		HideAfterLaunch    *bool   `json:"hideAfterLaunch"`
		Language           *string `json:"language"`
		RecentCount        *int    `json:"recentCount"`
	}
	type rawAppearance struct {
		Theme        *string    `json:"theme"`
		Transparency *float64   `json:"transparency"`
		ItemLayout   *string    `json:"itemLayout"`
		IconSize     *int       `json:"iconSize"`
		SidebarWidth *int       `json:"sidebarWidth"`
		ShowFileName *bool      `json:"showFileName"`
		CSS          *CSSColors `json:"css"`
	}
	type rawShortcuts struct {
		ShowHide         *string `json:"showHide"`
		CopyTime         *string `json:"copyTime"`
		TestNotification *string `json:"testNotification"`
		NotificationIcon *string `json:"notificationIcon"`
	}
	var raw struct {
		General    *rawGeneral    `json:"general"`
		Appearance *rawAppearance `json:"appearance"`
		Shortcuts  *rawShortcuts  `json:"shortcuts"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return Settings{}, err
	}
	s := DefaultSettings()
	if g := raw.General; g != nil {
		if g.AutoStart != nil {
			s.General.AutoStart = *g.AutoStart
		}
		if g.AutoStartMinimized != nil {
			s.General.AutoStartMinimized = *g.AutoStartMinimized
		}
		if g.MinimizeToTray != nil {
			s.General.MinimizeToTray = *g.MinimizeToTray
		}
		if g.HideTaskbar != nil {
			s.General.HideTaskbar = *g.HideTaskbar
		}
		if g.HideAfterLaunch != nil {
			s.General.HideAfterLaunch = *g.HideAfterLaunch
		}
		if g.Language != nil {
			s.General.Language = *g.Language
		}
		if g.RecentCount != nil {
			s.General.RecentCount = *g.RecentCount
		}
	}
	if a := raw.Appearance; a != nil {
		if a.Theme != nil {
			s.Appearance.Theme = *a.Theme
		}
		if a.Transparency != nil {
			s.Appearance.Transparency = *a.Transparency
		}
		if a.ItemLayout != nil {
			s.Appearance.ItemLayout = *a.ItemLayout
		}
		if a.IconSize != nil {
			s.Appearance.IconSize = *a.IconSize
		}
		if a.SidebarWidth != nil {
			s.Appearance.SidebarWidth = *a.SidebarWidth
		}
		if a.ShowFileName != nil {
			s.Appearance.ShowFileName = *a.ShowFileName
		}
		if a.CSS != nil {
			s.Appearance.CSS = *a.CSS
		}
	}
	if k := raw.Shortcuts; k != nil {
		if k.ShowHide != nil {
			s.Shortcuts.ShowHide = *k.ShowHide
		}
		if k.CopyTime != nil {
			s.Shortcuts.CopyTime = *k.CopyTime
		}
		if k.TestNotification != nil {
			s.Shortcuts.TestNotification = *k.TestNotification
		}
		if k.NotificationIcon != nil {
			s.Shortcuts.NotificationIcon = *k.NotificationIcon
		}
	}
	return NormalizeSettings(s), nil
}

// NormalizeSettings clamps numeric ranges and fills in what an old or partial
// settings file may leave empty.
func NormalizeSettings(s Settings) Settings {
	d := DefaultSettings()
	if isBlank(s.General.Language) {
		s.General.Language = d.General.Language
	}
	s.General.RecentCount = clamp(s.General.RecentCount, 0, 50)
	switch s.Appearance.Theme {
	case "light", "dark", "system":
	default:
		s.Appearance.Theme = d.Appearance.Theme
	}
	switch s.Appearance.ItemLayout {
	case "tile", "list":
	default:
		s.Appearance.ItemLayout = d.Appearance.ItemLayout
	}
	if s.Appearance.SidebarWidth <= 0 {
		s.Appearance.SidebarWidth = d.Appearance.SidebarWidth
	}
	s.Appearance.IconSize = clamp(s.Appearance.IconSize, 16, 256)
	switch {
	case s.Appearance.Transparency <= 0:
		s.Appearance.Transparency = 1
	case s.Appearance.Transparency < 0.1:
		s.Appearance.Transparency = 0.1
	case s.Appearance.Transparency > 1:
		s.Appearance.Transparency = 1
	}
	if s.Appearance.CSS == (CSSColors{}) {
		s.Appearance.CSS = d.Appearance.CSS
	}
	return s
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func isBlank(s string) bool {
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '\v', '\f', 0x00a0, 0x3000:
		default:
			return false
		}
	}
	return true
}
