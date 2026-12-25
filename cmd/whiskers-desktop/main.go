package main

import (
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/wailsapp/wails/v3/pkg/application"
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
	switch {
	case err == nil:
		if flag.NFlag() != 0 || flag.NArg() != 0 {
			log.Fatal("the packaged app uses its read-only target and does not accept arguments")
		}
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
	default:
		log.Fatalf("could not load the bundled target: %v", err)
	}

	view := newBookmarkView("http://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(target.Port)), filepath.Clean(target.Vault), token)
	web, err := fs.Sub(frontend, "web")
	if err != nil {
		log.Fatal(err)
	}
	app := application.New(application.Options{
		Name:     "Whiskers",
		Services: []application.Service{application.NewService(view)},
		Assets:   application.AssetOptions{Handler: application.BundledAssetFileServer(web)},
		Mac:      application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "Whiskers — " + filepath.Base(target.Vault),
		Width:  1120,
		Height: 760,
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
