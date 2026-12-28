package main

import (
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
	flag.Parse()
	executable, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	target, err := bundledTarget(executable)
	var token string
	var tokenErr error
	var view *BookmarkView
	macOSDir := filepath.Dir(executable)
	contents := filepath.Dir(macOSDir)
	helper := filepath.Join(contents, "Helpers", "whiskers-companion")
	portable := filepath.Base(macOSDir) == "MacOS" && filepath.Base(contents) == "Contents" && portableHelperExists(helper)
	switch {
	case err == nil:
		if flag.NFlag() != 0 || flag.NArg() != 0 {
			log.Fatal("the packaged app uses its bundled target and does not accept arguments")
		}
		if target.TokenFile != "" {
			// Browse without write access if the token is not usable. Settings shows the reason.
			token, tokenErr = privatetoken.ReadFile(target.TokenFile)
		}
	case errors.Is(err, os.ErrNotExist) && portable && (flag.NFlag() != 0 || flag.NArg() != 0):
		log.Fatal("the packaged app is read-only and does not accept arguments")
	case errors.Is(err, os.ErrNotExist) && flag.NFlag() != 0:
		target = desktopTarget{Port: *port, Vault: *test}
		if (*test == "") == (*live == "") || flag.NArg() != 0 {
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
		token = os.Getenv("WHISKERS_DESKTOP_TOKEN")
	case errors.Is(err, os.ErrNotExist) && portable:
		view = &BookmarkView{portable: &portableReader{helper: helper}}
	default:
		log.Fatalf("could not load the bundled target: %v", err)
	}

	title := "Whiskers"
	if view == nil {
		view = newBookmarkView("http://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(target.Port)), filepath.Clean(target.Vault), token)
		view.tokenErr = tokenErr
		title += " — " + filepath.Base(target.Vault)
	}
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
		Name:     "Whiskers",
		Services: []application.Service{application.NewService(view)},
		Assets:   application.AssetOptions{Handler: assets},
		Mac:      application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  title,
		Width:  1120,
		Height: 760,
	})
	scheme := "whiskers"
	if *test != "" || target.Port == 9877 {
		scheme = "whiskers-test"
	}
	app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(event *application.ApplicationEvent) {
		if digest := bookmarkLinkDigest(scheme, event.Context().URL()); digest != "" {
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

func portableHelperExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}
