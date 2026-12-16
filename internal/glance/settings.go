package glance

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
)

var settingsPageTemplate = mustParseTemplate("settings.html", "document.html")

const (
	settingsMaxRequestSize = 5 * 1024 * 1024
	settingsMaxIconSize    = 4 * 1024 * 1024
	settingsMaxBackups     = 20
)

// Parts of the config that can be changed through forms on the settings page
var settingsConfigKeys = []string{"home-page", "theme", "branding", "pages"}

var (
	uploadedIconNamePattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.(png|jpg|webp|gif|ico|svg)$`)
	uploadedIconUnsafeCharacters = regexp.MustCompile(`[^a-z0-9]+`)
	configBackupNamePattern      = regexp.MustCompile(`^config-[0-9-]+\.yml$`)
)

type settingsManager struct {
	server     *appServer
	iconsDir   string
	backupsDir string
}

func newSettingsManager(server *appServer) *settingsManager {
	dir := filepath.Dir(server.configPath)
	return &settingsManager{
		server:     server,
		iconsDir:   filepath.Join(dir, "icons"),
		backupsDir: filepath.Join(dir, "backups"),
	}
}

type settingsError struct {
	status  int
	message string
}

func (e *settingsError) Error() string { return e.message }

func badSettingsRequest(format string, args ...any) error {
	return &settingsError{http.StatusBadRequest, fmt.Sprintf(format, args...)}
}

func (s *settingsManager) registerRoutes(mux *http.ServeMux, app *application) {
	mux.HandleFunc("GET /settings", app.handleSettingsPageRequest)

	mux.HandleFunc("GET /user-icons/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !uploadedIconNamePattern.MatchString(name) {
			app.handleNotFound(w, r)
			return
		}

		// SVGs can contain scripts, which would run if the icon was to be opened on its own
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, filepath.Join(s.iconsDir, name))
	})

	// Without this any website could change settings by having its visitors' browsers send requests here
	crossOriginProtection := http.NewCrossOriginProtection()

	handle := func(pattern string, handler func(r *http.Request) (any, error)) {
		mux.Handle(pattern, crossOriginProtection.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if app.handleUnauthorizedResponse(w, r, showUnauthorizedJSON) {
				return
			}

			r.Body = http.MaxBytesReader(w, r.Body, settingsMaxRequestSize)
			response, err := handler(r)
			status := http.StatusOK

			if err != nil {
				status = http.StatusInternalServerError
				var asSettingsError *settingsError
				if errors.As(err, &asSettingsError) {
					status = asSettingsError.status
				} else {
					log.Printf("Settings request %s failed: %v", pattern, err)
				}
				response = map[string]string{"error": err.Error()}
			}

			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(response)
		})))
	}

	handle("GET /api/settings", s.handleGet)
	handle("PUT /api/settings", s.handleUpdate)
	handle("PUT /api/settings/raw", s.handleUpdateRaw)
	handle("POST /api/settings/convert", s.handleConvert)
	handle("GET /api/settings/containers", s.handleGetContainers)
	handle("POST /api/settings/icons", s.handleUploadIcon)
	handle("DELETE /api/settings/icons/{name}", s.handleDeleteIcon)
	handle("GET /api/settings/backups/{name}", s.handleGetBackup)
	handle("POST /api/settings/users", s.handleSetUser)
	handle("DELETE /api/settings/users/{name}", s.handleDeleteUser)
}

func (a *application) handleSettingsPageRequest(w http.ResponseWriter, r *http.Request) {
	if a.handleUnauthorizedResponse(w, r, redirectToLogin) {
		return
	}

	data := templateData{App: a}
	a.populateTemplateRequestData(&data.Request, r)

	var b bytes.Buffer
	if err := settingsPageTemplate.Execute(&b, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Write(b.Bytes())
}

func decodeSettingsRequest(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		return badSettingsRequest("invalid request: %v", err)
	}
	return nil
}

func settingsRevision(contents []byte) string {
	hash := sha256.Sum256(contents)
	return hex.EncodeToString(hash[:8])
}

type settingsResponse struct {
	Revision string                     `json:"revision"`
	Config   map[string]json.RawMessage `json:"config"`
	Raw      string                     `json:"raw"`
	// Set when the pages come from another file and therefore can't be changed through the forms
	PagesLocked bool               `json:"pages-locked"`
	Containers  *containerSettings `json:"containers"`
	Icons       []string           `json:"icons"`
	Backups     []string           `json:"backups"`
	Users       []string           `json:"users"`
}

func (s *settingsManager) handleGet(*http.Request) (any, error) {
	s.server.mu.Lock()
	defer s.server.mu.Unlock()
	return s.response()
}

func (s *settingsManager) response() (*settingsResponse, error) {
	contents, err := os.ReadFile(s.server.configPath)
	if err != nil {
		return nil, err
	}

	_, root, err := parseSettingsYAML(contents)
	if err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}

	containers, _, err := s.server.containers.get()
	if err != nil {
		return nil, err
	}

	// These are expected to not be null
	containers.Groups = append([]string{}, containers.Groups...)
	containers.Order = append([]string{}, containers.Order...)
	if containers.Containers == nil {
		containers.Containers = map[string]containerOverride{}
	}

	pages := yamlMapValue(root, "pages")
	ids := collectSettingsNodeIDs(pages)

	response := &settingsResponse{
		Revision:    settingsRevision(contents),
		Config:      make(map[string]json.RawMessage),
		Raw:         string(contents),
		PagesLocked: pages == nil || pages.Kind != yaml.SequenceNode,
		Containers:  containers,
		Icons:       listFilesMatching(s.iconsDir, uploadedIconNamePattern),
		Backups:     listFilesMatching(s.backupsDir, configBackupNamePattern),
		Users:       []string{},
	}
	slices.Reverse(response.Backups)

	for _, key := range settingsConfigKeys {
		response.Config[key] = yamlNodeAsJSON(yamlMapValue(root, key), ids.ids)
	}

	if users := yamlMapValue(yamlMapValue(root, "auth"), "users"); users != nil && users.Kind == yaml.MappingNode {
		keys, _ := yamlMapEntries(users)
		for _, key := range keys {
			response.Users = append(response.Users, key.Value)
		}
	}

	return response, nil
}

func listFilesMatching(dir string, pattern *regexp.Regexp) []string {
	names := []string{}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !entry.IsDir() && pattern.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names
}

func (s *settingsManager) handleUpdate(r *http.Request) (any, error) {
	var request struct {
		Revision   string                     `json:"revision"`
		Config     map[string]json.RawMessage `json:"config"`
		Containers *containerSettings         `json:"containers"`
	}
	if err := decodeSettingsRequest(r, &request); err != nil {
		return nil, err
	}

	if request.Containers != nil {
		if err := request.Containers.validate(); err != nil {
			return nil, badSettingsRequest("%v", err)
		}
	}

	saveContainers := func() error {
		if request.Containers == nil {
			return nil
		}
		return s.server.containers.save(request.Containers)
	}

	return s.updateConfig(request.Revision, saveContainers, func(contents []byte) ([]byte, error) {
		if len(request.Config) == 0 {
			return contents, nil
		}
		return updateSettingsYAML(contents, request.Config)
	})
}

func (s *settingsManager) handleUpdateRaw(r *http.Request) (any, error) {
	var request struct {
		Revision string `json:"revision"`
		Contents string `json:"contents"`
	}
	if err := decodeSettingsRequest(r, &request); err != nil {
		return nil, err
	}

	return s.updateConfig(request.Revision, nil, func([]byte) ([]byte, error) {
		return []byte(request.Contents), nil
	})
}

// Nothing gets written unless the resulting config is one that works. An empty revision skips the check for other changes.
func (s *settingsManager) updateConfig(
	revision string,
	alsoSave func() error,
	update func(contents []byte) ([]byte, error),
) (any, error) {
	s.server.mu.Lock()
	defer s.server.mu.Unlock()

	current, err := os.ReadFile(s.server.configPath)
	if err != nil {
		return nil, err
	}

	if revision != "" && revision != settingsRevision(current) {
		return nil, &settingsError{
			http.StatusConflict,
			"the config was changed somewhere else since this page was opened, reload the page and try again",
		}
	}

	updated, err := update(current)
	if err != nil {
		return nil, badSettingsRequest("%v", err)
	}

	if bytes.Equal(updated, current) {
		if alsoSave != nil {
			if err := alsoSave(); err != nil {
				return nil, err
			}
		}
		return s.response()
	}

	expanded, _, err := expandYAMLIncludes(updated, s.server.configPath, nil, 0)
	if err != nil {
		return nil, badSettingsRequest("%v", err)
	}

	app, err := s.server.build(expanded)
	if err != nil {
		return nil, badSettingsRequest("%v", err)
	}

	if app.settings == nil {
		log.Println("The settings page has been disabled through the config")
	}

	if err := s.backup(current); err != nil {
		return nil, fmt.Errorf("creating backup: %w", err)
	}

	// Not replaced through a rename since that would change the owner of the file
	// and isn't possible when the file itself is what's mounted into the container
	if err := os.WriteFile(s.server.configPath, updated, 0o644); err != nil {
		return nil, fmt.Errorf("writing config: %w", err)
	}

	if err := s.server.startLocked(app, expanded); err != nil {
		if restoreErr := os.WriteFile(s.server.configPath, current, 0o644); restoreErr != nil {
			log.Printf("Could not restore config: %v", restoreErr)
		}
		return nil, badSettingsRequest("%v", err)
	}

	if alsoSave != nil {
		if err := alsoSave(); err != nil {
			return nil, err
		}
	}

	return s.response()
}

func (s *settingsManager) backup(contents []byte) error {
	if err := os.MkdirAll(s.backupsDir, 0o755); err != nil {
		return err
	}

	// May contain credentials, so don't make it more accessible than the original
	mode := os.FileMode(0o600)
	if stat, err := os.Stat(s.server.configPath); err == nil {
		mode = stat.Mode().Perm()
	}

	name := "config-" + strings.ReplaceAll(time.Now().Format("20060102-150405.000"), ".", "-") + ".yml"
	if err := os.WriteFile(filepath.Join(s.backupsDir, name), contents, mode); err != nil {
		return err
	}

	backups := listFilesMatching(s.backupsDir, configBackupNamePattern)
	for len(backups) > settingsMaxBackups {
		os.Remove(filepath.Join(s.backupsDir, backups[0]))
		backups = backups[1:]
	}

	return nil
}

func (s *settingsManager) handleGetBackup(r *http.Request) (any, error) {
	name := r.PathValue("name")
	if !configBackupNamePattern.MatchString(name) {
		return nil, &settingsError{http.StatusNotFound, "backup not found"}
	}

	contents, err := os.ReadFile(filepath.Join(s.backupsDir, name))
	if err != nil {
		return nil, &settingsError{http.StatusNotFound, "backup not found"}
	}

	return map[string]string{"contents": string(contents)}, nil
}

// Used for editing individual widgets as YAML
func (s *settingsManager) handleConvert(r *http.Request) (any, error) {
	var request struct {
		YAML *string         `json:"yaml"`
		JSON json.RawMessage `json:"json"`
	}
	if err := decodeSettingsRequest(r, &request); err != nil {
		return nil, err
	}

	if request.YAML == nil {
		node, err := jsonToYAML(request.JSON)
		if err != nil {
			return nil, badSettingsRequest("%v", err)
		}

		encoded, err := encodeYAML(node)
		if err != nil {
			return nil, badSettingsRequest("%v", err)
		}

		return map[string]string{"yaml": string(encoded)}, nil
	}

	_, root, err := parseSettingsYAML([]byte(*request.YAML))
	if err != nil {
		return nil, badSettingsRequest("%v", err)
	}

	return map[string]json.RawMessage{"json": yamlNodeAsJSON(root, nil)}, nil
}

type settingsContainer struct {
	Name    string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Status  string `json:"status"`
	Project string `json:"project"`
	Icon    string `json:"status-icon"`
	// Possible ports to link to, starting with the one that's used by default
	Ports       []settingsContainerPort `json:"ports"`
	DefaultPort uint16                  `json:"default-port"`
	Defaults    struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Icon        string `json:"icon"`
		Group       string `json:"group"`
		Parent      string `json:"parent"`
		Hide        bool   `json:"hide"`
		SameTab     bool   `json:"same-tab"`
		URL         string `json:"url"`
	} `json:"defaults"`
}

type settingsContainerPort struct {
	Public  uint16 `json:"public"`
	Private uint16 `json:"private"`
	HTTPS   bool   `json:"https"`
}

func (s *settingsManager) handleGetContainers(*http.Request) (any, error) {
	containers, err := fetchDockerContainersFromSource(s.dockerSource())
	if err != nil {
		return nil, &settingsError{http.StatusBadGateway, fmt.Sprintf(
			"could not list containers, is the Docker socket mounted? (%v)", err,
		)}
	}

	stacks := resolveDockerContainerStacks(containers)
	result := make([]settingsContainer, len(containers))

	for i := range containers {
		c := &containers[i]
		sc := &result[i]
		sc.Name = c.name()
		sc.Image = c.Image
		sc.State = strings.ToLower(c.State)
		sc.Status = c.Status
		sc.Icon = dockerContainerStateToStateIcon(c)
		sc.Project = c.Labels["com.docker.compose.project"]
		sc.DefaultPort = c.defaultWebPort()
		sc.Ports = []settingsContainerPort{}
		for _, port := range c.reachablePorts() {
			sc.Ports = append(sc.Ports, settingsContainerPort{port.PublicPort, port.PrivatePort, isHTTPSPort(port)})
		}

		sc.Defaults.Name = deriveDockerContainerName(c, true)
		sc.Defaults.Description = c.Labels[dockerContainerLabelDescription]
		sc.Defaults.Icon = c.Labels[dockerContainerLabelIcon]
		sc.Defaults.Group = c.Labels[dockerContainerLabelCategory]
		sc.Defaults.Parent = stacks[c.name()]
		sc.Defaults.Hide = isDockerContainerHidden(c, false)
		sc.Defaults.SameTab = stringToBool(c.Labels[dockerContainerLabelSameTab])
		sc.Defaults.URL = c.Labels[dockerContainerLabelURL]
	}

	slices.SortFunc(result, func(a, b settingsContainer) int { return cmp.Compare(a.Name, b.Name) })
	return map[string]any{"containers": result}, nil
}

// Widgets can each use a different source, go with the first one
func (s *settingsManager) dockerSource() string {
	source := ""

	if contents, _, err := parseYAMLIncludes(s.server.configPath); err == nil {
		if contents, err = parseConfigVariables(contents); err == nil {
			var document yaml.Node
			if yaml.Unmarshal(contents, &document) == nil {
				var search func(node *yaml.Node)
				search = func(node *yaml.Node) {
					if source != "" {
						return
					}
					if t := yamlMapValue(node, "type"); t != nil && t.Value == "docker-containers" {
						if path := yamlMapValue(node, "sock-path"); path != nil {
							source = path.Value
						}
					}
					for _, child := range node.Content {
						search(child)
					}
				}
				search(&document)
			}
		}
	}

	return cmp.Or(source, defaultDockerSocketPath)
}

func (s *settingsManager) handleUploadIcon(r *http.Request) (any, error) {
	file, header, err := r.FormFile("icon")
	if err != nil {
		return nil, badSettingsRequest("could not read the uploaded file, it may be larger than 4MB")
	}
	defer file.Close()

	contents, err := io.ReadAll(io.LimitReader(file, settingsMaxIconSize+1))
	if err != nil {
		return nil, err
	}

	if len(contents) > settingsMaxIconSize {
		return nil, badSettingsRequest("icons can't be larger than 4MB")
	}

	extension := map[string]string{
		"image/png":    "png",
		"image/jpeg":   "jpg",
		"image/webp":   "webp",
		"image/gif":    "gif",
		"image/x-icon": "ico",
	}[http.DetectContentType(contents)]

	originalExtension := filepath.Ext(header.Filename)
	if extension == "" && strings.EqualFold(originalExtension, ".svg") && bytes.Contains(contents, []byte("<svg")) {
		extension = "svg"
	}

	if extension == "" {
		return nil, badSettingsRequest("unsupported file type, icons must be a PNG, JPG, WebP, GIF, ICO or SVG")
	}

	basename := strings.ToLower(strings.TrimSuffix(filepath.Base(header.Filename), originalExtension))
	basename = strings.Trim(uploadedIconUnsafeCharacters.ReplaceAllString(basename, "-"), "-")
	basename = cmp.Or(strings.Trim(basename[:min(len(basename), 40)], "-"), "icon")

	// Having the hash in the name allows for replacing an icon with another one that has the same file name
	hash := sha256.Sum256(contents)
	name := basename + "-" + hex.EncodeToString(hash[:4]) + "." + extension

	if err := os.MkdirAll(s.iconsDir, 0o755); err != nil {
		return nil, err
	}

	if err := os.WriteFile(filepath.Join(s.iconsDir, name), contents, 0o644); err != nil {
		return nil, err
	}

	return map[string]string{"name": name}, nil
}

func (s *settingsManager) handleDeleteIcon(r *http.Request) (any, error) {
	name := r.PathValue("name")
	if !uploadedIconNamePattern.MatchString(name) {
		return nil, &settingsError{http.StatusNotFound, "icon not found"}
	}

	if err := os.Remove(filepath.Join(s.iconsDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	return map[string]bool{"ok": true}, nil
}

func (s *settingsManager) updateUsers(update func(auth, users *yaml.Node) error) (any, error) {
	return s.updateConfig("", nil, func(contents []byte) ([]byte, error) {
		document, root, err := parseSettingsYAML(contents)
		if err != nil {
			return nil, err
		}

		child := func(node *yaml.Node, key string) *yaml.Node {
			value := yamlMapValue(node, key)
			if value == nil || value.Kind != yaml.MappingNode {
				value = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				setYAMLMapValue(node, key, value)
			}
			return value
		}

		auth := child(root, "auth")
		users := child(auth, "users")
		if err := update(auth, users); err != nil {
			return nil, err
		}

		if len(users.Content) == 0 {
			setYAMLMapValue(root, "auth", nil)
		}

		return encodeYAML(document)
	})
}

func (s *settingsManager) handleSetUser(r *http.Request) (any, error) {
	var request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeSettingsRequest(r, &request); err != nil {
		return nil, err
	}

	// Same limits as when logging in
	if len(request.Username) < 3 || len(request.Username) > 50 {
		return nil, badSettingsRequest("the username must be between 3 and 50 characters")
	}

	// bcrypt doesn't support more than 72 bytes
	if len(request.Password) < 6 || len(request.Password) > 72 {
		return nil, badSettingsRequest("the password must be between 6 and 72 characters")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(request.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	return s.updateUsers(func(auth, users *yaml.Node) error {
		if key := yamlMapValue(auth, "secret-key"); key == nil || key.Value == "" {
			secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
			if err != nil {
				return err
			}
			setYAMLMapValue(auth, "secret-key", newYAMLString(secret))
		}

		user := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		setYAMLMapValue(user, "password-hash", newYAMLString(string(hash)))
		setYAMLMapValue(users, request.Username, user)
		return nil
	})
}

func (s *settingsManager) handleDeleteUser(r *http.Request) (any, error) {
	return s.updateUsers(func(_, users *yaml.Node) error {
		setYAMLMapValue(users, r.PathValue("name"), nil)
		return nil
	})
}
