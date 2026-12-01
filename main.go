package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var appIconPNG []byte

// trayIconPNG is the bun cropped tight (about 98% of the canvas, like Meron's
// tray-color.png): the app icon's padding makes it look small in a tray.
//
//go:embed build/tray-color.png
var trayIconPNG []byte

// trayIconMonoPNG is a black glyph on transparent; macOS uses it as a template
// image so the menu bar recolours it for light, dark and tinted bars.
// Rendered from build/tray-mono.svg at 56px, centred on a 64px canvas.
//
//go:embed build/trayicon-mono.png
var trayIconMonoPNG []byte

// trayMonochromeSupported is true where the tray can show a monochrome icon that
// follows the bar's colours. Wails only exposes that on macOS (template images);
// on Linux and Windows a black glyph would vanish on a dark panel.
const trayMonochromeSupported = runtime.GOOS == "darwin"

type trayIconSetter interface {
	SetIcon(icon []byte) *application.SystemTray
	SetTemplateIcon(icon []byte) *application.SystemTray
}

func applyTrayIcon(tray trayIconSetter, monochrome bool) {
	if trayMonochromeSupported && monochrome {
		tray.SetTemplateIcon(trayIconMonoPNG)
	} else {
		tray.SetIcon(trayIconPNG)
	}
}

const commandLineHelp = `Meronpan — local translator and MCP server

Usage: meronpan [flags]

Flags:
  --background   Start hidden in the system tray
  -h, --help     Show this help message
`

func main() {
	if cliFlagRequested(os.Args[1:], "-h", "--help") {
		fmt.Print(commandLineHelp)
		return
	}

	app := NewApp()
	app.startInBackground = backgroundRequested(os.Args[1:])
	app.windowHidden.Store(app.startInBackground)

	native := application.New(application.Options{
		Name: "Meronpan",
		Icon: appIconPNG,
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Linux: application.LinuxOptions{
			ProgramName: linuxProgramName(),
		},
		Services: []application.Service{
			application.NewService(&desktopService{app: app}),
		},
		ShouldQuit: app.shouldQuit,
		Assets: application.AssetOptions{
			Handler: func() http.Handler {
				staticHandler := application.AssetFileServerFS(assets)
				bgHandler := bergamot.AssetHandler(app.bergamotStore())
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasPrefix(r.URL.Path, bergamot.AssetPrefix) {
						bgHandler.ServeHTTP(w, r)
						return
					}
					staticHandler.ServeHTTP(w, r)
				})
			}(),
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: appUniqueID(),
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				app.HandleSecondInstanceLaunch(data.Args)
			},
		},
		OnShutdown: func() {
			app.Shutdown()
		},
	})

	winState := loadWindowState(app.stateDir)
	app.windowTracker = newWindowTracker(app.stateDir, winState)

	winOpts := application.WebviewWindowOptions{
		Title:     "Meronpan",
		Width:     winState.Width,
		Height:    winState.Height,
		MinWidth:  minWindowWidth,
		MinHeight: minWindowHeight,
		Hidden:    app.startInBackground,
	}
	// A hidden window can't start maximised, and Meron starts meronpan with
	// --background, so maximise on the first show instead of losing the state.
	var maximiseOnFirstShow atomic.Bool
	maximiseOnFirstShow.Store(winState.Maximised && app.startInBackground)
	if winState.Maximised && !app.startInBackground {
		winOpts.StartState = application.WindowStateMaximised
	}
	window := native.Window.NewWithOptions(winOpts)

	app.windowTracker.bindSampler(func() (int, int, bool, bool) {
		if app.windowHidden.Load() || window.IsMinimised() || window.IsFullscreen() {
			return 0, 0, false, false
		}
		if window.IsMaximised() {
			return 0, 0, true, true
		}
		w, h := window.Size()
		return w, h, false, true
	})

	app.bindRuntime(
		func() {
			if window.IsMinimised() {
				window.UnMinimise()
			}
			window.Show()
			if maximiseOnFirstShow.Swap(false) {
				window.Maximise()
			}
			window.Focus()
		},
		func() {
			window.Hide()
		},
		func() {
			native.Quit()
		},
		func(name string, data any) {
			native.Event.Emit(name, data)
		},
	)
	app.bindOpenExternal(func(rawURL string) {
		_ = native.Browser.OpenURL(rawURL)
	})

	if runtime.GOOS == "darwin" {
		window.OnWindowEvent(events.Mac.WindowShow, func(_ *application.WindowEvent) {
			app.windowHidden.Store(false)
		})
	}

	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if app.handleWindowClosing() {
			event.Cancel()
		}
	})

	tray := native.SystemTray.New()
	applyTrayIcon(tray, app.prefs.TrayMonochrome == nil || *app.prefs.TrayMonochrome)
	tray.SetTooltip("Meronpan")
	tray.OnClick(func() {
		app.ShowMainWindow()
	})
	trayMenu := native.NewMenu()
	initialTrayLabels := trayLabelsForLanguage(app.prefs.Language)
	showItem := trayMenu.Add(initialTrayLabels.Show).OnClick(func(_ *application.Context) {
		app.ShowMainWindow()
	})
	trayMenu.AddSeparator()
	quitItem := trayMenu.Add(initialTrayLabels.Quit).OnClick(func(_ *application.Context) {
		app.Quit()
	})
	tray.SetMenu(trayMenu)
	app.bindTrayIconUpdater(func(monochrome bool) {
		applyTrayIcon(tray, monochrome)
	})
	app.bindTrayUpdater(func(lang string) {
		labels := trayLabelsForLanguage(lang)
		showItem.SetLabel(labels.Show)
		quitItem.SetLabel(labels.Quit)
		trayMenu.Update()
	})

	if err := native.Run(); err != nil {
		log.Fatal(err)
	}
}

// desktopService exposes only the command bridge to the frontend.
type desktopService struct {
	app *App
}

func (s *desktopService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	installDesktopEntry()
	s.app.Startup(ctx)
	return nil
}

func (s *desktopService) Invoke(command string, payload map[string]any) (any, error) {
	return s.app.Invoke(command, payload)
}
