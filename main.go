// GoLauncher is OopsLauncher rewritten in Go with MyGo's native UI: an app
// launcher and file manager that lives in the notification area.
//
//	go run .            # development
//	go tool mygo build  # packaged app and Windows installer in build/
package main

import (
	"log"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/object-1ve/GoLauncher/internal/app"
	"github.com/object-1ve/GoLauncher/internal/store"
	"github.com/object-1ve/GoLauncher/internal/win"
)

const appName = "GoLauncher"

func main() {
	mygo.App.SetName(appName)

	if !mygo.App.RequestSingleInstanceLock() {
		return // the running instance takes over
	}

	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(dir)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	a := app.New(st)

	mygo.App.OnSecondInstance(func([]string, string) { a.ShowMain() })
	mygo.App.OnWindowAllClosed(func() {}) // keep running in the tray
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.Flush() })

	mygo.App.WhenReady(func() {
		a.Win = mygo.NewWindow(mygo.WindowOptions{
			Title:           appName,
			Width:           1200,
			Height:          800,
			MinWidth:        720,
			MinHeight:       480,
			StateKey:        "main",
			Hidden:          true,
			Frameless:       true,
			SkipTaskbar:     a.Settings.General.HideTaskbar,
			BackgroundColor: "light-dark(#f5f5f7, #1c1c1e)",
			Content:         ui.View(a.View),
		})
		a.Win.OnClose(func(e *mygo.CloseEvent) {
			if a.Settings.General.MinimizeToTray {
				e.PreventDefault()
				a.Win.Hide()
			}
		})
		win.DisableWindowAnimation(a.Win.NativeHandle())

		a.SetTray(mygo.NewTray)
		a.Start()
		a.ApplyShortcuts()

		if !strings.Contains(strings.Join(os.Args[1:], " "), "--minimized") {
			a.ShowMain()
		}
		a.CheckUpdate(false)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
