package glance

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var dockerContainersWidgetTemplate = mustParseTemplate("docker-containers.html", "widget-base.html")

const defaultDockerSocketPath = "/var/run/docker.sock"

type dockerContainersWidget struct {
	widgetBase           `yaml:",inline"`
	HideByDefault        bool                         `yaml:"hide-by-default"`
	RunningOnly          bool                         `yaml:"running-only"`
	StoppedOnly          bool                         `yaml:"stopped-only"`
	HideGroups           bool                         `yaml:"hide-groups"`
	Category             string                       `yaml:"category"`
	SockPath             string                       `yaml:"sock-path"`
	FormatContainerNames bool                         `yaml:"format-container-names"`
	Groups               []dockerContainerGroup       `yaml:"-"`
	settingsVersion      uint64                       `yaml:"-"`
	LabelOverrides       map[string]map[string]string `yaml:"containers"`
}

func (widget *dockerContainersWidget) initialize() error {
	widget.withTitle("Docker Containers").withCacheDuration(1 * time.Minute)

	if widget.SockPath == "" {
		widget.SockPath = defaultDockerSocketPath
	}

	return nil
}

func (widget *dockerContainersWidget) containerSettings() (*containerSettings, uint64, error) {
	if widget.Providers == nil || widget.Providers.containerSettings == nil {
		return &containerSettings{}, 0, nil
	}

	return widget.Providers.containerSettings.get()
}

// Changes made in the settings page should show up straight away rather than once the cache expires
func (widget *dockerContainersWidget) requiresUpdate(now *time.Time) bool {
	if widget.widgetBase.requiresUpdate(now) {
		return true
	}

	_, version, _ := widget.containerSettings()
	return version != widget.settingsVersion
}

func (widget *dockerContainersWidget) update(ctx context.Context) {
	settings, version, err := widget.containerSettings()
	widget.settingsVersion = version
	if err != nil {
		widget.canContinueUpdateAfterHandlingErr(err)
		return
	}

	containers, err := fetchDockerContainers(widget, settings)
	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	settings.sort(containers)

	// When only a single category is being shown its name would just be repeated
	if widget.HideGroups || widget.Category != "" {
		widget.Groups = nil
		if len(containers) > 0 {
			widget.Groups = []dockerContainerGroup{{Containers: containers}}
		}
	} else {
		widget.Groups = settings.group(containers)
	}
}

func (widget *dockerContainersWidget) Render() template.HTML {
	return widget.renderTemplate(widget, dockerContainersWidgetTemplate)
}

const (
	dockerContainerLabelHide        = "glance.hide"
	dockerContainerLabelName        = "glance.name"
	dockerContainerLabelURL         = "glance.url"
	dockerContainerLabelDescription = "glance.description"
	dockerContainerLabelSameTab     = "glance.same-tab"
	dockerContainerLabelIcon        = "glance.icon"
	dockerContainerLabelID          = "glance.id"
	dockerContainerLabelParent      = "glance.parent"
	dockerContainerLabelCategory    = "glance.category"
)

const (
	dockerContainerStateIconOK     = "ok"
	dockerContainerStateIconPaused = "paused"
	dockerContainerStateIconWarn   = "warn"
	dockerContainerStateIconOther  = "other"
)

var dockerContainerStateIconPriorities = map[string]int{
	dockerContainerStateIconWarn:   0,
	dockerContainerStateIconOther:  1,
	dockerContainerStateIconPaused: 2,
	dockerContainerStateIconOK:     3,
}

type dockerContainerJsonResponse struct {
	ID         string                `json:"Id"`
	Names      []string              `json:"Names"`
	Image      string                `json:"Image"`
	State      string                `json:"State"`
	Status     string                `json:"Status"`
	Labels     dockerContainerLabels `json:"Labels"`
	Ports      []dockerContainerPort `json:"Ports"`
	HostConfig struct {
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`

	stackParent *dockerContainerJsonResponse
}

type dockerContainerLabels map[string]string

func (l *dockerContainerLabels) getOrDefault(label, def string) string {
	if l == nil {
		return def
	}

	v, ok := (*l)[label]
	if !ok {
		return def
	}

	if v == "" {
		return def
	}

	return v
}

type dockerContainer struct {
	Name string
	// The actual name of the container in Docker
	ContainerName string
	Group         string
	URL           string
	SameTab       bool
	Image         string
	State         string
	StateText     string
	StateIcon     string
	Description   string
	Icon          customIconField
	Children      dockerContainerList
}

type dockerContainerList []dockerContainer

func (containers dockerContainerList) sortByStateIconThenName() {
	p := &dockerContainerStateIconPriorities

	sort.SliceStable(containers, func(a, b int) bool {
		if containers[a].StateIcon != containers[b].StateIcon {
			return (*p)[containers[a].StateIcon] < (*p)[containers[b].StateIcon]
		}

		return strings.ToLower(containers[a].Name) < strings.ToLower(containers[b].Name)
	})
}

func dockerContainerStateToStateIcon(container *dockerContainerJsonResponse) string {
	if strings.Contains(strings.ToLower(container.Status), "(unhealthy)") {
		return dockerContainerStateIconWarn
	}

	switch strings.ToLower(container.State) {
	case "running":
		return dockerContainerStateIconOK
	case "paused":
		return dockerContainerStateIconPaused
	case "exited", "dead":
		return dockerContainerStateIconWarn
	default:
		return dockerContainerStateIconOther
	}
}

func fetchDockerContainers(widget *dockerContainersWidget, settings *containerSettings) (dockerContainerList, error) {
	containers, err := fetchDockerContainersFromSource(widget.SockPath)
	if err != nil {
		return nil, fmt.Errorf("fetching containers: %w", err)
	}

	settings.applyTo(containers)
	applyDockerContainerLabelOverrides(containers, widget.LabelOverrides)

	containers = filterDockerContainersByState(containers, widget.RunningOnly, widget.StoppedOnly)
	containers, children := groupDockerContainerChildren(containers, widget.HideByDefault, widget.Category)
	dockerContainers := make(dockerContainerList, 0, len(containers))

	for i := range containers {
		container := &containers[i]
		dc := newDockerContainer(container, widget.FormatContainerNames)

		if id := container.Labels.getOrDefault(dockerContainerLabelID, ""); id != "" {
			for j := range children[id] {
				dc.Children = append(dc.Children, newDockerContainer(&children[id][j], widget.FormatContainerNames))
			}
		}

		dc.Children.sortByStateIconThenName()

		for i := range dc.Children {
			if dc.Children[i].StateIcon == dockerContainerStateIconWarn {
				dc.StateIcon = dockerContainerStateIconWarn
				break
			}
		}

		dockerContainers = append(dockerContainers, dc)
	}

	return dockerContainers, nil
}

func newDockerContainer(container *dockerContainerJsonResponse, formatName bool) dockerContainer {
	return dockerContainer{
		Name:          deriveDockerContainerName(container, formatName),
		ContainerName: container.name(),
		Group:         container.Labels.getOrDefault(dockerContainerLabelCategory, ""),
		URL:           container.Labels.getOrDefault(dockerContainerLabelURL, ""),
		Description:   container.Labels.getOrDefault(dockerContainerLabelDescription, ""),
		SameTab:       stringToBool(container.Labels.getOrDefault(dockerContainerLabelSameTab, "false")),
		Image:         container.Image,
		State:         strings.ToLower(container.State),
		StateText:     strings.ToLower(container.Status),
		StateIcon:     dockerContainerStateToStateIcon(container),
		Icon:          newCustomIconField(container.Labels.getOrDefault(dockerContainerLabelIcon, "si:docker")),
	}
}

// Filters by state and settles which containers are stacked. This has to happen at the same time since
// a container which matches should still be shown on its own when the one it's stacked under doesn't.
func filterDockerContainersByState(containers []dockerContainerJsonResponse, runningOnly, stoppedOnly bool) []dockerContainerJsonResponse {
	matches := func(c *dockerContainerJsonResponse) bool {
		isRunning := slices.Contains([]string{"running", "paused", "restarting"}, strings.ToLower(c.State))
		return !(runningOnly && !isRunning) && !(stoppedOnly && isRunning)
	}

	byName := make(map[string]*dockerContainerJsonResponse, len(containers))
	for i := range containers {
		byName[containers[i].name()] = &containers[i]
	}

	for name, parentName := range resolveDockerContainerStacks(containers) {
		byName[name].stackParent = byName[parentName]
	}

	filtered := make([]dockerContainerJsonResponse, 0, len(containers))
	for i := range containers {
		c := &containers[i]
		if !matches(c) {
			continue
		}

		delete(c.Labels, dockerContainerLabelParent)

		if parent := c.stackParent; parent != nil {
			c.Labels[dockerContainerLabelCategory] = parent.Labels[dockerContainerLabelCategory]

			if matches(parent) {
				if parent.Labels[dockerContainerLabelID] == "" {
					parent.Labels[dockerContainerLabelID] = dockerContainerIDPrefix + parent.name()
				}

				delete(c.Labels, dockerContainerLabelID)
				c.Labels[dockerContainerLabelParent] = parent.Labels[dockerContainerLabelID]
			} else if isDockerContainerHidden(parent, false) {
				continue
			}
		}

		filtered = append(filtered, *c)
	}

	return filtered
}

func deriveDockerContainerName(container *dockerContainerJsonResponse, formatNames bool) string {
	if v := container.Labels.getOrDefault(dockerContainerLabelName, ""); v != "" {
		return v
	}

	if len(container.Names) == 0 || container.Names[0] == "" {
		return "n/a"
	}

	name := strings.TrimLeft(container.Names[0], "/")

	if formatNames {
		name = strings.ReplaceAll(name, "_", " ")
		name = strings.ReplaceAll(name, "-", " ")

		words := strings.Split(name, " ")
		for i := range words {
			if len(words[i]) > 0 {
				words[i] = strings.ToUpper(words[i][:1]) + words[i][1:]
			}
		}
		name = strings.Join(words, " ")
	}

	return name
}

func groupDockerContainerChildren(
	containers []dockerContainerJsonResponse,
	hideByDefault bool,
	category string,
) (
	[]dockerContainerJsonResponse,
	map[string][]dockerContainerJsonResponse,
) {
	parents := make([]dockerContainerJsonResponse, 0, len(containers))
	children := make(map[string][]dockerContainerJsonResponse)

	for i := range containers {
		container := &containers[i]

		if isDockerContainerHidden(container, hideByDefault) {
			continue
		}

		isParent := container.Labels.getOrDefault(dockerContainerLabelID, "") != ""
		parent := container.Labels.getOrDefault(dockerContainerLabelParent, "")

		if !isParent && parent != "" {
			// Children inherit the category of their parent, so they're not filtered here
			children[parent] = append(children[parent], *container)
			continue
		}

		// We have to filter here instead of using the `filters` parameter of Docker's API
		// because the user may define a category override within their config
		if category != "" && container.Labels.getOrDefault(dockerContainerLabelCategory, "") != category {
			continue
		}

		parents = append(parents, *container)
	}

	return parents, children
}

func isDockerContainerHidden(container *dockerContainerJsonResponse, hideByDefault bool) bool {
	if v := container.Labels.getOrDefault(dockerContainerLabelHide, ""); v != "" {
		return stringToBool(v)
	}

	return hideByDefault
}

func fetchDockerContainersFromSource(source string) ([]dockerContainerJsonResponse, error) {
	var requestBaseURL string

	var client *http.Client
	if strings.HasPrefix(source, "tcp://") || strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		client = &http.Client{}
		var err error
		requestBaseURL, err = dockerContainersRemoteSourceURL(source)
		if err != nil {
			return nil, err
		}
	} else {
		requestBaseURL = "http://docker"
		client = &http.Client{
			Transport: &http.Transport{
				DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
					return net.Dial("unix", source)
				},
			},
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, "GET", requestBaseURL+"/containers/json?all=true", nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("sending request to socket: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("non-200 response status: %s", response.Status)
	}

	var containers []dockerContainerJsonResponse
	if err := json.NewDecoder(response.Body).Decode(&containers); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}

	for i := range containers {
		container := &containers[i]
		isHostNetwork := container.HostConfig.NetworkMode == "host"

		// Docker doesn't list the ports of containers which are stopped or on the host's network
		if len(container.Ports) == 0 && (isHostNetwork || container.State != "running") {
			container.Ports = fetchConfiguredDockerContainerPorts(ctx, client, requestBaseURL, container.ID, isHostNetwork)
		}
	}

	return containers, nil
}

// These can't change without the container being recreated, which also changes its ID
var configuredDockerContainerPortsCache sync.Map

func fetchConfiguredDockerContainerPorts(
	ctx context.Context,
	client *http.Client,
	baseURL string,
	containerID string,
	isHostNetwork bool,
) []dockerContainerPort {
	if cached, ok := configuredDockerContainerPortsCache.Load(containerID); ok {
		return cached.([]dockerContainerPort)
	}

	request, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/containers/"+url.PathEscape(containerID)+"/json", nil)
	if err != nil {
		return nil
	}

	response, err := client.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()

	var details struct {
		Config struct {
			ExposedPorts map[string]struct{} `json:"ExposedPorts"`
		} `json:"Config"`
		HostConfig struct {
			PortBindings map[string][]struct {
				HostIP   string `json:"HostIp"`
				HostPort string `json:"HostPort"`
			} `json:"PortBindings"`
		} `json:"HostConfig"`
	}

	// Only used to come up with links, so it's fine to go without when
	// for example a socket proxy doesn't allow access to this endpoint
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&details) != nil {
		return nil
	}

	ports := make([]dockerContainerPort, 0)
	add := func(ip, private, public string) {
		number, protocol, _ := strings.Cut(private, "/")
		privatePort, err := strconv.ParseUint(number, 10, 16)
		if err != nil {
			return
		}

		publicPort, err := strconv.ParseUint(public, 10, 16)
		if err != nil {
			return
		}

		ports = append(ports, dockerContainerPort{
			IP: ip, PrivatePort: uint16(privatePort), PublicPort: uint16(publicPort), Type: protocol,
		})
	}

	if isHostNetwork {
		for port := range details.Config.ExposedPorts {
			number, _, _ := strings.Cut(port, "/")
			add("", port, number)
		}
	} else {
		for port, bindings := range details.HostConfig.PortBindings {
			for _, binding := range bindings {
				add(binding.HostIP, port, binding.HostPort)
			}
		}
	}

	configuredDockerContainerPortsCache.Store(containerID, ports)
	return ports
}

func applyDockerContainerLabelOverrides(
	containers []dockerContainerJsonResponse,
	labelOverrides map[string]map[string]string,
) {
	for i := range containers {
		container := &containers[i]

		for label, value := range labelOverrides[container.name()] {
			if container.Labels == nil {
				container.Labels = make(dockerContainerLabels)
			}

			container.Labels["glance."+label] = value
		}
	}
}

func dockerContainersRemoteSourceURL(source string) (string, error) {
	parsed, err := url.Parse(source)
	if err != nil {
		return "", fmt.Errorf("parsing URL: %w", err)
	}

	scheme := parsed.Scheme
	if scheme == "tcp" {
		scheme = "http"
	}

	port := parsed.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}

	return scheme + "://" + net.JoinHostPort(parsed.Hostname(), port), nil
}
