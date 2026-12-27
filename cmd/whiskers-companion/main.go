package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/atayarani/desktop-kit/companion"
	"github.com/atayarani/whiskers/internal/vault"
)

type companionVault struct {
	*vault.Vault
	// This lock covers one companion process. Use a vault lock before supporting multiple writers.
	mu sync.Mutex
}

func openConfiguredVault(test, live string) (*companionVault, error) {
	var root *vault.Vault
	var err error
	switch {
	case test != "" && live == "":
		root, err = vault.OpenTest(test)
	case live != "" && test == "":
		root, err = vault.OpenLive(live)
	default:
		return nil, fmt.Errorf("pass exactly one of -test-vault or -live-vault")
	}
	if err != nil {
		return nil, err
	}
	return &companionVault{Vault: root}, nil
}

func main() {
	test := flag.String("test-vault", "", "absolute path of a synthetic Whiskers vault")
	live := flag.String("live-vault", "", "absolute path of an existing live Whiskers vault")
	port := flag.Int("port", 0, "loopback port (0 selects a free port)")
	tokenFile := flag.String("capture-token-file", "", "absolute path of a private capture token file")
	snapshotVault := flag.String("snapshot-vault", "", "print one read-only snapshot of a compatible vault")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected positional arguments")
	}
	if *snapshotVault != "" {
		if flag.NFlag() != 1 {
			log.Fatal("-snapshot-vault must be used alone")
		}
		root, err := vault.OpenSnapshot(*snapshotVault)
		if err != nil {
			log.Fatal(err)
		}
		defer root.Close()
		data, err := root.List()
		if err != nil {
			log.Fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(data); err != nil {
			log.Fatal(err)
		}
		return
	}
	vault, err := openConfiguredVault(*test, *live)
	if err != nil {
		log.Fatal(err)
	}
	defer vault.Close()
	token, err := captureToken(os.Getenv("WHISKERS_CAPTURE_TOKEN"), *tokenFile)
	if err != nil {
		log.Fatal(err)
	}
	if err := run(vault, *port, token, os.Getenv("WHISKERS_CAPTURE_ORIGIN"), os.Getenv("WHISKERS_DESKTOP_TOKEN")); err != nil {
		log.Fatal(err)
	}
}

func run(vault *companionVault, port int, token, origin, desktopToken string) error {
	if desktopToken != "" && (!validCaptureToken(desktopToken) || desktopToken == token) {
		return fmt.Errorf("WHISKERS_DESKTOP_TOKEN must contain 64 hex characters and differ from the capture token")
	}
	if token != "" && !validCaptureToken(token) {
		return fmt.Errorf("capture token must contain 64 hex characters")
	}
	if origin != "" && (token == "" || !companion.ValidExtensionOrigin(origin)) {
		return fmt.Errorf("WHISKERS_CAPTURE_ORIGIN requires a capture token and a chrome-extension:// origin")
	}
	listener, err := companion.ListenLoopback(port)
	if err != nil {
		return err
	}
	address := listener.Addr().String()
	server := &http.Server{
		Handler:           bookmarksHandler(vault, address, token, origin, desktopToken),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	fmt.Printf("Whiskers companion listening at http://%s for %s\n", address, vault.Name())
	return server.Serve(listener)
}

func bookmarksHandler(vault *companionVault, address, token, captureOrigin, desktopToken string) http.HandlerFunc {
	capture := captureHandler(vault, token)
	return func(w http.ResponseWriter, r *http.Request) {
		captureRoute := r.URL.Path == "/v1/captures" && token != ""
		origin := r.Header.Get("Origin")
		if r.Host != address || (origin != "" && (!captureRoute || origin != captureOrigin)) {
			http.Error(w, "only local app requests are accepted", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if captureRoute {
			capture(w, r)
			return
		}
		if desktopToken != "" && (r.URL.Path == "/v1/trash" || r.URL.Path == "/v1/restore") {
			vault.handleMove(w, r, desktopToken)
			return
		}
		if r.URL.Path != "/bookmarks.json" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "read only", http.StatusMethodNotAllowed)
			return
		}
		vault.mu.Lock()
		data, err := vault.List()
		vault.mu.Unlock()
		if err != nil {
			log.Printf("list vault: %v", err)
			http.Error(w, "could not read the vault", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(data); err != nil {
			log.Printf("send bookmark list: %v", err)
		}
	}
}
