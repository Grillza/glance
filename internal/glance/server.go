package glance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const defaultConfig = `# Created automatically, everything in here can be changed from the settings page
pages:
  - name: Home
    slug: home
    width: slim
    columns:
      - size: full
        widgets:
          - type: docker-containers
            title: Containers
            format-container-names: true
`

func createDefaultConfigIfMissing(configPath string) error {
	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return err
	}

	log.Printf("No config found, creating %s", configPath)
	return os.WriteFile(configPath, []byte(defaultConfig), 0o644)
}

// Serves the current application and allows for it to be
// replaced without interrupting requests or closing the port
type appServer struct {
	configPath string
	containers *containerSettingsStore
	failed     chan error

	handler atomic.Pointer[http.Handler]

	mu       sync.Mutex
	contents []byte
	http     *http.Server
}

func newAppServer(configPath string) *appServer {
	return &appServer{
		configPath: configPath,
		containers: newContainerSettingsStore(filepath.Join(filepath.Dir(configPath), "containers.yml")),
		failed:     make(chan error, 1),
	}
}

func (s *appServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	(*s.handler.Load()).ServeHTTP(w, r)
}

func (s *appServer) isRunning(contents []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Equal(s.contents, contents)
}

// Takes contents with the includes already expanded
func (s *appServer) build(contents []byte) (*application, error) {
	config, err := newConfigFromYAML(contents)
	if err != nil {
		return nil, err
	}

	config.containerSettings = s.containers
	app, err := newApplication(config)
	if err != nil {
		return nil, err
	}

	if !config.Server.DisableSettings {
		app.settings = newSettingsManager(s)
	}

	return app, nil
}

func (s *appServer) apply(contents []byte) error {
	app, err := s.build(contents)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startLocked(app, contents)
}

// Must be called while holding the lock
func (s *appServer) startLocked(app *application, contents []byte) error {
	config := &app.Config.Server
	address := fmt.Sprintf("%s:%d", config.Host, config.Port)

	var listener net.Listener
	if s.http == nil || s.http.Addr != address {
		var err error
		if listener, err = net.Listen("tcp", address); err != nil {
			return fmt.Errorf("starting server: %w", err)
		}
	}

	handler := app.handler()
	s.handler.Store(&handler)
	s.contents = contents

	if listener == nil {
		return nil
	}

	if previous := s.http; previous != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			previous.Shutdown(ctx)
		}()
	}

	server := &http.Server{
		Addr:              address,
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
	}
	s.http = server

	log.Printf("Starting server on %s (base-url: \"%s\", assets-path: \"%s\")", address, config.BaseURL, config.AssetsPath)

	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			s.failed <- err
		}
	}()

	return nil
}
