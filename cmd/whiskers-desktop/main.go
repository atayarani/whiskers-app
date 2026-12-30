package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/atayarani/whiskers/extension"
	privatetoken "github.com/atayarani/whiskers/internal/token"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed web
var frontend embed.FS

func main() {
	port := flag.Int("port", 0, "port of the companion")
	test := flag.String("test-vault", "", "absolute path of the expected test vault")
	live := flag.String("live-vault", "", "absolute path of the expected live vault")
	readOnly := flag.Bool("read-only", false, "browse without any change to the vault")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected arguments")
	}
	vaultFlags := *test != "" || *live != ""
	executable, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	target, err := bundledTarget(executable)
	var view *BookmarkView
	macOSDir := filepath.Dir(executable)
	contents := filepath.Dir(macOSDir)
	helper := filepath.Join(contents, "Helpers", "whiskers-companion")
	portable := filepath.Base(macOSDir) == "MacOS" && filepath.Base(contents) == "Contents" && portableHelperExists(helper)
	switch {
	case err == nil:
		if vaultFlags || *port != 0 {
			log.Fatal("the packaged app uses its bundled target and accepts only -read-only")
		}
		var token string
		var tokenErr error
		if target.TokenFile != "" && !*readOnly {
			// Browse without write access if the token is not usable. Settings shows the reason.
			token, tokenErr = privatetoken.ReadFile(target.TokenFile)
		}
		view = newTargetView(target, token)
		view.session().tokenErr = tokenErr
		view.session().test = target.Port == testPort
	case errors.Is(err, os.ErrNotExist) && portable:
		if vaultFlags {
			log.Fatal("the packaged app accepts only -read-only and -port")
		}
		if *port < 0 || *port > 65535 {
			log.Fatal("pass a valid port")
		}
		view = &BookmarkView{client: localClient(), portable: &portableReader{helper: helper}, port: *port, readOnly: *readOnly}
		view.restore(context.Background())
	case errors.Is(err, os.ErrNotExist) && vaultFlags:
		// An explicit target never reads or changes the saved Finder preference.
		target = desktopTarget{Port: *port, Vault: *test}
		if (*test == "") == (*live == "") {
			log.Fatal("pass -port and exactly one of -test-vault or -live-vault")
		}
		if *live != "" {
			target.Vault = *live
		}
		if !target.valid() {
			log.Fatal("pass a valid port and an absolute vault path")
		}
		target.Vault, err = filepath.EvalSymlinks(target.Vault)
		if err != nil {
			log.Fatal(err)
		}
		token := os.Getenv("WHISKERS_DESKTOP_TOKEN")
		if *readOnly {
			token = ""
		}
		view = newTargetView(target, token)
		view.session().test = *test != "" || target.Port == testPort
	default:
		log.Fatalf("could not load the bundled target: %v", err)
	}
	view.readOnly = *readOnly
	defer view.close()
	web, err := fs.Sub(frontend, "web")
	if err != nil {
		log.Fatal(err)
	}
	assets := http.NewServeMux()
	themes := http.FileServerFS(extension.ThemeAssets)
	assets.Handle("GET /ghostty.mjs", themes)
	assets.Handle("GET /palette.mjs", themes)
	assets.Handle("/", application.BundledAssetFileServer(web))
	app := application.New(application.Options{
		OnShutdown: view.close,
		Name:       "Whiskers",
		Services:   []application.Service{application.NewService(view)},
		Assets:     application.AssetOptions{Handler: assets},
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  windowTitle(view),
		Width:  1120,
		Height: 760,
	})
	view.changed = func() { window.SetTitle(windowTitle(view)) }
	app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(event *application.ApplicationEvent) {
		if digest := bookmarkLinkDigest(view.linkScheme(), event.Context().URL()); digest != "" {
			view.bookmarkLink.Store(&digest)
			window.UnMinimise()
			window.Focus()
			app.Event.Emit("bookmark-link")
		}
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func newTargetView(target desktopTarget, token string) *BookmarkView {
	return newBookmarkView("http://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(target.Port)), filepath.Clean(target.Vault), token)
}

func windowTitle(view *BookmarkView) string {
	if vault := view.vault(); vault != "" {
		return "Whiskers — " + filepath.Base(vault)
	}
	return "Whiskers"
}

func portableHelperExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}
