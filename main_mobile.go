//go:build android || ios

package main

import (
	"context"
	"embed"
	"log"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

var mobileMainOnce sync.Once

func main() {
	// Android calls nativeInit -> go main() each time MainActivity is created.
	// If the Activity was destroyed and recreated inside the same process,
	// keep the already-running Wails app alive instead of starting a second
	// instance (which fails and terminates the process).
	mobileMainOnce.Do(runMobileApp)
}

func runMobileApp() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}

	app := NewApp()

	native := application.New(application.Options{
		Name: "Meronpan",
		Services: []application.Service{
			application.NewService(&desktopService{app: app}),
		},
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
		OnShutdown: func() {
			app.Shutdown()
		},
	})

	native.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Meronpan",
	})

	app.bindRuntime(func(name string, data any) {
		native.Event.Emit(name, data)
	})
	app.bindOpenExternal(func(rawURL string) {
		application.Mobile.OpenURL(rawURL)
	})

	native.Event.OnApplicationEvent(events.Common.LowMemory, func(_ *application.ApplicationEvent) {
		native.Event.Emit("bergamot.lowMemory", map[string]any{})
		go func() {
			runtime.GC()
			debug.FreeOSMemory()
		}()
	})

	if err := native.Run(); err != nil {
		log.Fatal(err)
	}
}

// desktopService keeps the same Wails service name as desktop so the frontend
// Call.ByName("main.desktopService.Invoke", ...) bridge works unchanged.
type desktopService struct {
	app *App
}

func (s *desktopService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.app.Startup(ctx)
	return nil
}

func (s *desktopService) Invoke(command string, payload map[string]any) (any, error) {
	return s.app.Invoke(command, payload)
}
