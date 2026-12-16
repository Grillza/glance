package glance

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// A hostname which can never resolve, used within links that should point to whatever
// address the dashboard is being viewed from. It gets replaced when serving the page.
const autoHostPlaceholder = "glance-host.invalid"

const (
	containerLinkDefault = ""       // glance.url label if there is one, otherwise the published port
	containerLinkPort    = "port"   // server address + published port, ignoring the label
	containerLinkCustom  = "custom" // user defined URL
	containerLinkNone    = "none"
)

const (
	containerSortStatus = "" // containers with problems first, then by name
	containerSortName   = "name"
	containerSortManual = "manual"
)

// Customisations made through the settings page, these take priority over container labels.
// Pointers are used where there's a difference between "not customised" and "set to nothing".
type containerOverride struct {
	Name        *string `yaml:"name,omitempty" json:"name,omitempty"`
	Description *string `yaml:"description,omitempty" json:"description,omitempty"`
	Icon        *string `yaml:"icon,omitempty" json:"icon,omitempty"`
	Group       *string `yaml:"group,omitempty" json:"group,omitempty"`
	Parent      *string `yaml:"parent,omitempty" json:"parent,omitempty"`
	Hide        *bool   `yaml:"hide,omitempty" json:"hide,omitempty"`
	SameTab     *bool   `yaml:"same-tab,omitempty" json:"same-tab,omitempty"`
	Link        string  `yaml:"link,omitempty" json:"link,omitempty"`
	Port        uint16  `yaml:"port,omitempty" json:"port,omitempty"`
	Scheme      string  `yaml:"scheme,omitempty" json:"scheme,omitempty"`
	Path        string  `yaml:"path,omitempty" json:"path,omitempty"`
	URL         string  `yaml:"url,omitempty" json:"url,omitempty"`
}

type containerSettings struct {
	// IP or hostname used for automatic links, the address that
	// the dashboard is being viewed from is used when empty
	ServerAddress string                       `yaml:"server-address,omitempty" json:"server-address"`
	Sort          string                       `yaml:"sort,omitempty" json:"sort"`
	Groups        []string                     `yaml:"groups,omitempty" json:"groups"`
	Order         []string                     `yaml:"order,omitempty" json:"order"`
	Containers    map[string]containerOverride `yaml:"containers,omitempty" json:"containers"`
}

var serverAddressPattern = regexp.MustCompile(`^[a-zA-Z0-9.\-_:\[\]]*$`)

func (s *containerSettings) validate() error {
	s.ServerAddress = strings.TrimSpace(s.ServerAddress)
	if !serverAddressPattern.MatchString(s.ServerAddress) {
		return errors.New("server address must be just an IP or hostname, without http:// or a path")
	}

	if !slices.Contains([]string{containerSortStatus, containerSortName, containerSortManual}, s.Sort) {
		return fmt.Errorf("unknown container sort order: %s", s.Sort)
	}

	for name, c := range s.Containers {
		switch c.Link {
		case containerLinkDefault, containerLinkPort, containerLinkNone, containerLinkCustom:
		default:
			return fmt.Errorf("container %s: unknown link type %s", name, c.Link)
		}

		if c.Scheme != "" && c.Scheme != "http" && c.Scheme != "https" {
			return fmt.Errorf("container %s: scheme must be http or https", name)
		}
	}

	return nil
}

// Keeps the customisations in a file next to the config and
// picks up on changes made to that file by something else
type containerSettingsStore struct {
	path string

	mu       sync.Mutex
	loaded   bool
	modTime  time.Time
	size     int64
	version  uint64
	settings containerSettings
}

func newContainerSettingsStore(path string) *containerSettingsStore {
	return &containerSettingsStore{path: path}
}

// The returned settings must not be modified. The version changes whenever the settings do.
func (s *containerSettingsStore) get() (*containerSettings, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stat, err := os.Stat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		if !s.loaded || s.size != 0 {
			s.loaded, s.size, s.modTime = true, 0, time.Time{}
			s.settings = containerSettings{}
			s.version++
		}

		settings := s.settings
		return &settings, s.version, nil
	} else if err != nil {
		return nil, s.version, err
	}

	if !s.loaded || stat.Size() != s.size || !stat.ModTime().Equal(s.modTime) {
		contents, err := os.ReadFile(s.path)
		if err != nil {
			return nil, s.version, err
		}

		var parsed containerSettings
		if err := yaml.Unmarshal(contents, &parsed); err != nil {
			return nil, s.version, fmt.Errorf("parsing %s: %w", s.path, err)
		}

		if err := parsed.validate(); err != nil {
			return nil, s.version, fmt.Errorf("parsing %s: %w", s.path, err)
		}

		s.settings = parsed
		s.loaded, s.size, s.modTime = true, stat.Size(), stat.ModTime()
		s.version++
	}

	settings := s.settings
	return &settings, s.version, nil
}

func (s *containerSettingsStore) save(settings *containerSettings) error {
	var b bytes.Buffer
	b.WriteString("# Container customisations, managed by the settings page\n")

	encoder := yaml.NewEncoder(&b)
	encoder.SetIndent(2)
	if err := encoder.Encode(settings); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.WriteFile(s.path, b.Bytes(), 0o644); err != nil {
		return err
	}

	s.loaded = false // re-read on next use
	return nil
}

type dockerContainerPort struct {
	IP          string `json:"IP"`
	PrivatePort uint16 `json:"PrivatePort"`
	PublicPort  uint16 `json:"PublicPort"`
	Type        string `json:"Type"`
}

// Commonly published ports which don't serve a web page
var nonWebPorts = []uint16{
	21, 22, 25, 53, 67, 123, 139, 445, 465, 587, 853, 993, 1433, 1883, 2222, 3306,
	5432, 5672, 6379, 6881, 8883, 11211, 22000, 25565, 27017, 51413, 51820,
}

// TCP ports through which the container can be reached from other devices, best guess for the web UI first
func (c *dockerContainerJsonResponse) reachablePorts() []dockerContainerPort {
	ports := make([]dockerContainerPort, 0, len(c.Ports))

	for _, port := range c.Ports {
		if port.Type != "tcp" || port.PublicPort == 0 {
			continue
		}

		if ip := net.ParseIP(port.IP); ip != nil && ip.IsLoopback() {
			continue
		}

		// The same port is usually present twice, for IPv4 and IPv6
		if !slices.ContainsFunc(ports, func(p dockerContainerPort) bool { return p.PublicPort == port.PublicPort }) {
			ports = append(ports, port)
		}
	}

	rank := func(p dockerContainerPort) int {
		switch {
		case slices.Contains(nonWebPorts, p.PrivatePort):
			return 3
		case isHTTPSPort(p):
			return 2
		case p.PrivatePort == 80:
			return 0
		default:
			return 1
		}
	}

	slices.SortStableFunc(ports, func(a, b dockerContainerPort) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.PublicPort, b.PublicPort))
	})

	return ports
}

func isHTTPSPort(p dockerContainerPort) bool {
	return slices.Contains([]uint16{443, 8443, 9443}, p.PrivatePort)
}

// Returns 0 if there's no port that's likely to be a web UI
func (c *dockerContainerJsonResponse) defaultWebPort() uint16 {
	ports := c.reachablePorts()
	if len(ports) == 0 || slices.Contains(nonWebPorts, ports[0].PrivatePort) {
		return 0
	}

	return ports[0].PublicPort
}

func (c *dockerContainerJsonResponse) name() string {
	return strings.TrimLeft(itemAtIndexOrDefault(c.Names, 0, ""), "/")
}

func (s *containerSettings) linkForContainer(c *dockerContainerJsonResponse) string {
	o := s.Containers[c.name()]
	address := cmp.Or(s.ServerAddress, autoHostPlaceholder)

	switch o.Link {
	case containerLinkNone:
		return ""
	case containerLinkCustom:
		return strings.ReplaceAll(o.URL, "{host}", address)
	case containerLinkDefault:
		if label := c.Labels.getOrDefault(dockerContainerLabelURL, ""); label != "" {
			return label
		}
	}

	port := cmp.Or(o.Port, c.defaultWebPort())
	if port == 0 {
		return ""
	}

	scheme := o.Scheme
	if scheme == "" {
		scheme = "http"
		for _, p := range c.reachablePorts() {
			if p.PublicPort == port && isHTTPSPort(p) {
				scheme = "https"
			}
		}
	}

	if strings.Count(address, ":") > 1 && !strings.HasPrefix(address, "[") {
		address = "[" + address + "]"
	}

	path := o.Path
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	return scheme + "://" + address + ":" + strconv.Itoa(int(port)) + path
}

// Customisations are applied by overriding the container's labels, that way
// everything which works through labels can also be changed from the settings page
func (s *containerSettings) applyTo(containers []dockerContainerJsonResponse) {
	labelForName := make(map[string]string, len(containers))

	for i := range containers {
		c := &containers[i]
		if c.Labels == nil {
			c.Labels = make(dockerContainerLabels)
		}
		if id := c.Labels[dockerContainerLabelID]; id != "" {
			labelForName[c.name()] = id
		}
	}

	for i := range containers {
		c := &containers[i]
		c.Labels[dockerContainerLabelURL] = s.linkForContainer(c)

		o, ok := s.Containers[c.name()]
		if !ok {
			continue
		}

		for label, value := range map[string]*string{
			dockerContainerLabelName:        o.Name,
			dockerContainerLabelDescription: o.Description,
			dockerContainerLabelIcon:        o.Icon,
			dockerContainerLabelCategory:    o.Group,
		} {
			if value != nil {
				c.Labels[label] = *value
			}
		}

		if o.Hide != nil {
			c.Labels[dockerContainerLabelHide] = strconv.FormatBool(*o.Hide)
		}

		if o.SameTab != nil {
			c.Labels[dockerContainerLabelSameTab] = strconv.FormatBool(*o.SameTab)
		}

		if o.Parent != nil {
			parent := *o.Parent
			if parent != "" {
				parent = cmp.Or(labelForName[parent], dockerContainerIDPrefix+parent)
			}
			c.Labels[dockerContainerLabelParent] = parent
		}
	}
}

// Containers without a glance.id label can be referenced by using this prefix and their name
const dockerContainerIDPrefix = "container:"

// Maps the name of every stacked container to the name of the container at the top
// of its stack. Containers whose parent doesn't exist are not considered stacked.
func resolveDockerContainerStacks(containers []dockerContainerJsonResponse) map[string]string {
	nameOfID := make(map[string]string, len(containers)*2)
	for i := range containers {
		c := &containers[i]
		nameOfID[dockerContainerIDPrefix+c.name()] = c.name()
		if id := c.Labels[dockerContainerLabelID]; id != "" {
			nameOfID[id] = c.name()
		}
	}

	parentOf := make(map[string]string)
	for i := range containers {
		c := &containers[i]
		if parent := nameOfID[c.Labels[dockerContainerLabelParent]]; parent != "" && parent != c.name() {
			parentOf[c.name()] = parent
		}
	}

	stacks := make(map[string]string, len(parentOf))
	for name := range parentOf {
		top, seen := name, map[string]bool{}
		for parentOf[top] != "" && !seen[top] {
			seen[top] = true
			top = parentOf[top]
		}

		// Containers stacked on top of each other in a loop, show all of them separately
		if seen[top] {
			continue
		}

		stacks[name] = top
	}

	return stacks
}

func (s *containerSettings) sort(containers dockerContainerList) {
	switch s.Sort {
	case containerSortName, containerSortManual:
		position := make(map[string]int, len(s.Order))
		if s.Sort == containerSortManual {
			for i, name := range s.Order {
				position[name] = i - len(s.Order)
			}
		}

		slices.SortStableFunc(containers, func(a, b dockerContainer) int {
			return cmp.Or(
				cmp.Compare(position[a.ContainerName], position[b.ContainerName]),
				cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			)
		})
	default:
		containers.sortByStateIconThenName()
	}
}

type dockerContainerGroup struct {
	Name       string
	Containers dockerContainerList
}

// Splits already sorted containers into groups, those without one go last
func (s *containerSettings) group(containers dockerContainerList) []dockerContainerGroup {
	byName := make(map[string]dockerContainerList)
	for _, c := range containers {
		byName[c.Group] = append(byName[c.Group], c)
	}

	names := make([]string, 0, len(byName))
	for name := range byName {
		if name != "" && !slices.Contains(s.Groups, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	names = append(slices.Clone(s.Groups), names...)

	groups := make([]dockerContainerGroup, 0, len(byName))
	for _, name := range names {
		if len(byName[name]) > 0 {
			groups = append(groups, dockerContainerGroup{Name: name, Containers: byName[name]})
			delete(byName, name)
		}
	}

	if ungrouped := byName[""]; len(ungrouped) > 0 {
		groups = append(groups, dockerContainerGroup{
			Name:       ternary(len(groups) > 0, "Other", ""),
			Containers: ungrouped,
		})
	}

	return groups
}
