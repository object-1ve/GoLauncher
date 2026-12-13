package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/object-1ve/GoLauncher/internal/fsx"
	"github.com/object-1ve/GoLauncher/internal/model"
	"github.com/object-1ve/GoLauncher/internal/win"
)

// iconFetchLimit caps shell icon extraction. MyGo runs it on the main thread,
// so a whole grid asking at once would stall category switches.
const iconFetchLimit = 3

// iconCache maps a shared icon key to its decoded bitmap. Keys are the ones
// win.SharedIconKey produces, so a whole directory or extension decodes once.
type iconCache struct {
	mu      sync.Mutex
	bitmaps map[string]*ui.Bitmap
	pending map[string]bool
	sem     chan struct{}
	scale   float64
	onReady func()
}

func modMillis(t time.Time) int64 {
	if t.IsZero() {
		return time.Now().UnixMilli()
	}
	return t.UnixMilli()
}

func newIconCache() *iconCache {
	return &iconCache{
		bitmaps: map[string]*ui.Bitmap{},
		pending: map[string]bool{},
		sem:     make(chan struct{}, iconFetchLimit),
		scale:   1,
	}
}

// loadLogo reads the icon that ships in resources/icon.png: the same artwork
// is the executable's icon, and the old app shows it in its title bar.
func (a *App) loadLogo() {
	if a.Logo != nil || len(a.trayIcon) > 0 {
		return
	}
	dir, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, "icon.png"))
	if err != nil {
		return
	}
	a.trayIcon = data
	if bitmap, err := ui.DecodeBitmapScaled(data, 96); err == nil {
		a.Logo = bitmap
	}
}

// bitmap returns the icon for path, kicking off extraction when it is not
// cached yet. It must run on the main thread; the extraction finishes on a
// goroutine and the bitmap is stored by fetch.
func (c *iconCache) bitmap(path string, size int) *ui.Bitmap {
	px := c.px(size)
	key := win.SharedIconKey(path, px)
	c.mu.Lock()
	b := c.bitmaps[key]
	start := b == nil && !c.pending[key]
	if start {
		c.pending[key] = true
	}
	c.mu.Unlock()
	if start {
		c.fetch(key, path, px)
	}
	return b
}

func (c *iconCache) px(size int) int {
	c.mu.Lock()
	scale := c.scale
	c.mu.Unlock()
	return int(float64(size)*scale + 0.5)
}

func (c *iconCache) fetch(key, path string, px int) {
	go func() {
		c.sem <- struct{}{}
		data, err := mygo.Shell.FileIcon(path, px)
		<-c.sem
		mygo.RunOnMain(func() {
			c.mu.Lock()
			delete(c.pending, key)
			c.mu.Unlock()
			if err != nil {
				return
			}
			b, err := ui.DecodeBitmap(data)
			if err != nil {
				return
			}
			c.mu.Lock()
			c.bitmaps[key] = b
			c.mu.Unlock()
			if c.onReady != nil {
				c.onReady()
			}
		})
	}()
}

// refreshScale re-reads the display scale so icons are extracted sharp.
func (c *iconCache) refreshScale() {
	scale := 1.0
	for _, d := range mygo.Screen.Displays() {
		scale = max(scale, d.ScaleFactor)
	}
	c.mu.Lock()
	c.scale = scale
	c.mu.Unlock()
}

// forget drops every cached icon, for a theme or scale change.
func (c *iconCache) forget() {
	c.mu.Lock()
	c.bitmaps = map[string]*ui.Bitmap{}
	c.mu.Unlock()
}

// displayIcon is the text glyph shown while a path's bitmap is not ready.
// Icon may hold a data URI (the Start-menu scan and entries created by older
// builds store one); drawing that as text floods the grid with base64.
func displayIcon(f model.FileInfo) string {
	if icon := strings.TrimSpace(f.Icon); icon != "" && !strings.HasPrefix(icon, "data:") {
		return icon
	}
	return emojiFor(f)
}

// textPreviewExts are the extensions whose content the old app inlined.
var textPreviewExts = map[string]bool{
	"txt": true, "md": true, "json": true, "js": true, "ts": true,
	"html": true, "css": true, "py": true, "rs": true, "c": true,
	"cpp": true, "h": true, "hpp": true, "go": true, "sql": true,
	"yml": true, "yaml": true, "toml": true, "xml": true,
}

// buildFileInfo reads one path off disk into a launcher entry, resolving a
// .lnk to its target and arguments first.
func buildFileInfo(path string) (model.FileInfo, error) {
	abs, err := fsx.ToAbsPath(path)
	if err != nil {
		return model.FileInfo{}, err
	}
	original := filepath.Base(abs)
	target, args, ok := win.ResolveShortcut(abs)
	if !ok {
		target, args = abs, ""
	}
	info, err := os.Stat(target)
	if err != nil {
		return model.FileInfo{}, err
	}

	name := filepath.Base(target)
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	f := model.FileInfo{
		Name:       name,
		Path:       target,
		Size:       info.Size(),
		Type:       ext,
		Icon:       "",
		IsPinned:   new(false),
		OpenCount:  new(int64(0)),
		Category:   nil,
		CreatedAt:  new(nowMillis()),
		ModifiedAt: new(modMillis(info.ModTime())),
	}
	if info.IsDir() {
		f.Type = "directory"
	}
	if args != "" {
		f.Args = new(args)
	}
	if ok {
		f.DisplayName = fsx.DisplayName(original)
	} else {
		f.DisplayName = fsx.DisplayName(name)
	}
	if !info.IsDir() && info.Size() < 1<<20 && textPreviewExts[strings.ToLower(ext)] {
		if data, err := os.ReadFile(target); err == nil {
			s := string(data)
			f.Content = &s
		}
	}
	calculated := !info.IsDir()
	f.DirSizeCalculated = &calculated
	reparse := win.IsReparsePoint(target)
	f.IsReparsePoint = &reparse
	f.Exists = true
	return f, nil
}
