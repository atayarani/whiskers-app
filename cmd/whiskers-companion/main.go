package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/atayarani/desktop-kit/companion"
	"github.com/atayarani/whiskers/internal/vault"
)

type companionVault struct {
	*vault.Vault
	// Serialize requests inside the process that holds the writer lock.
	mu            sync.Mutex
	brokenPreview *brokenPreview
	mergePreview  *mergePreview
	tagPreview    *tagPreview
	// writes serializes whole write requests and guards history.
	writes  sync.Mutex
	history []undoEntry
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
	desktopTokenFile := flag.String("desktop-token-file", "", "absolute path of a private desktop management token file")
	snapshotVault := flag.String("snapshot-vault", "", "print one read-only snapshot of a compatible vault")
	healthVault := flag.String("health-vault", "", "print one read-only report for the desktop helper")
	backupSource := flag.String("backup-vault", "", "copy a compatible vault into a new backup folder")
	backupParent := flag.String("backup-dir", "", "private folder that receives the new backup")
	stopOnStdin := flag.Bool("stop-on-stdin-close", false, "finish requests and exit when standard input closes")
	flag.Parse()
	if *stopOnStdin {
		// The app reads the log through a pipe. If the app dies, a log line must not stop a write.
		signal.Ignore(syscall.SIGPIPE)
	}
	if flag.NArg() != 0 {
		log.Fatal("unexpected positional arguments")
	}
	if *backupSource != "" || *backupParent != "" {
		if flag.NFlag() != 2 || *backupSource == "" || *backupParent == "" {
			log.Fatal("use -backup-vault with -backup-dir and no other flag")
		}
		path, err := backupVault(*backupSource, *backupParent)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(path)
		return
	}
	if *snapshotVault != "" || *healthVault != "" {
		if flag.NFlag() != 1 {
			log.Fatal("use one read-only vault helper flag alone")
		}
		root, err := vault.OpenSnapshot(cmp.Or(*snapshotVault, *healthVault))
		if err != nil {
			log.Fatal(err)
		}
		defer root.Close()
		var data any
		if *healthVault != "" {
			data, err = root.Health()
		} else {
			data, err = root.List()
		}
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
	token, err := tokenFrom(os.Getenv("WHISKERS_CAPTURE_TOKEN"), *tokenFile, "WHISKERS_CAPTURE_TOKEN", "-capture-token-file")
	if err != nil {
		log.Fatal(err)
	}
	desktopToken, err := tokenFrom(os.Getenv("WHISKERS_DESKTOP_TOKEN"), *desktopTokenFile, "WHISKERS_DESKTOP_TOKEN", "-desktop-token-file")
	if err != nil {
		log.Fatal(err)
	}
	origin := os.Getenv("WHISKERS_CAPTURE_ORIGIN")
	if desktopToken != "" && (!validCaptureToken(desktopToken) || desktopToken == token) {
		log.Fatal("the desktop token must contain 64 hex characters and differ from the capture token")
	}
	if token != "" && !validCaptureToken(token) {
		log.Fatal("capture token must contain 64 hex characters")
	}
	if origin != "" && (token == "" || !companion.ValidExtensionOrigin(origin)) {
		log.Fatal("WHISKERS_CAPTURE_ORIGIN requires a capture token and a chrome-extension:// origin")
	}
	if token != "" || desktopToken != "" {
		lock, err := vault.lockWriter()
		if err != nil {
			log.Fatal(err)
		}
		defer lock.Close()
		restored, err := vault.RecoverMoves()
		for _, name := range restored {
			log.Printf("recovered %s after an interrupted move", name)
		}
		if err != nil {
			log.Printf("could not recover every interrupted move: %v", err)
		}
	}
	var stop chan struct{}
	if *stopOnStdin {
		stop = make(chan struct{})
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			close(stop)
		}()
	}
	if err := serve(vault, *port, token, origin, desktopToken, stop); err != nil {
		log.Fatal(err)
	}
}

func (v *companionVault) lockWriter() (*os.File, error) {
	// Lock the opened directory, not its path or a removable lock file.
	dir, err := v.Open(".")
	if err != nil {
		return nil, fmt.Errorf("open vault directory for writer lock: %w", err)
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		dir.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("a write-enabled companion already holds the vault lock")
		}
		return nil, fmt.Errorf("take vault writer lock: %w", err)
	}
	return dir, nil
}

// serve runs until the listener fails, or until stop closes and the current requests finish.
func serve(vault *companionVault, port int, token, origin, desktopToken string, stop <-chan struct{}) error {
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
	stopped := make(chan error, 1)
	if stop != nil {
		go func() {
			<-stop
			ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
			defer cancel()
			stopped <- server.Shutdown(ctx)
		}()
	}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-stopped
}

func bookmarksHandler(vault *companionVault, address, token, captureOrigin, desktopToken string) http.HandlerFunc {
	capture := captureHandler(vault, token)
	return func(w http.ResponseWriter, r *http.Request) {
		captureRoute := false
		switch r.URL.Path {
		case "/v1/captures", "/v1/captures/options", "/v1/captures/check":
			captureRoute = token != ""
		}
		origin := r.Header.Get("Origin")
		if r.Host != address || (origin != "" && (!captureRoute || origin != captureOrigin)) {
			http.Error(w, "only local app requests are accepted", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		route := func(w http.ResponseWriter) {
			if captureRoute {
				switch r.URL.Path {
				case "/v1/captures/options":
					vault.handleCaptureOptions(w, r, token)
				case "/v1/captures/check":
					vault.handleCaptureCheck(w, r, token)
				default:
					capture(w, r)
				}
				return
			}
			if desktopToken != "" && (r.URL.Path == "/v1/trash" || r.URL.Path == "/v1/restore") {
				vault.handleMove(w, r, desktopToken)
				return
			}
			if desktopToken != "" {
				switch r.URL.Path {
				case "/v1/desktop/captures", "/v1/desktop/filing", "/v1/desktop/filing-options":
					vault.handleDesktopFiling(w, r, desktopToken)
					return
				case "/v1/desktop/move":
					vault.handleMove(w, r, desktopToken)
					return
				case "/v1/desktop/tags":
					vault.handleTags(w, r, desktopToken)
					return
				case "/v1/desktop/collection-merge":
					vault.handleCollectionMerge(w, r, desktopToken)
					return
				case "/v1/desktop/collection":
					vault.handleCollection(w, r, desktopToken)
					return
				case "/v1/desktop/raindrop":
					vault.handleRaindrop(w, r, desktopToken)
					return
				case "/v1/desktop/edit":
					vault.handleDesktopEdit(w, r, desktopToken)
					return
				case "/v1/desktop/broken":
					vault.handleBrokenMove(w, r, desktopToken)
					return
				case "/v1/desktop/review":
					vault.handleReview(w, r, desktopToken)
					return
				case "/v1/desktop/enrich":
					vault.handleEnrich(w, r, desktopToken)
					return
				case "/v1/desktop/undo":
					vault.handleUndo(w, r, desktopToken)
					return
				case "/v1/desktop/backup":
					vault.handleBackup(w, r, desktopToken)
					return
				}
			}
			if r.URL.Path != "/bookmarks.json" && r.URL.Path != "/v1/vault-health" {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "read only", http.StatusMethodNotAllowed)
				return
			}
			vault.mu.Lock()
			var data any
			var err error
			if r.URL.Path == "/v1/vault-health" {
				data, err = vault.Health()
			} else {
				data, err = vault.List()
			}
			vault.mu.Unlock()
			if err != nil {
				log.Printf("read vault: %v", err)
				http.Error(w, "could not read the vault", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(data); err != nil {
				log.Printf("send vault data: %v", err)
			}
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			route(w)
			return
		}
		vault.journal(w, r, desktopToken, route)
	}
}
