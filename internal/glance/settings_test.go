package glance

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const settingsTestConfig = `# Shared list
services: &services
  - title: Immich # photos
    url: http://10.0.0.1:2283

theme:
  primary-color: 210 80 70

pages:
  # first page
  - name: Most Used
    slug: home
    columns:
      - size: full
        widgets:
          - type: monitor
            title: Most Used
            sites: *services
  - name: All
    columns:
      - size: full
        widgets:
          # every container
          - type: docker-containers
            title: All
          - type: monitor
            title: Also Used
            sites: *services
`

func settingsTestPages(t *testing.T, contents string) []map[string]any {
	t.Helper()
	_, root, err := parseSettingsYAML([]byte(contents))
	if err != nil {
		t.Fatal(err)
	}
	pages := yamlMapValue(root, "pages")
	var parsed []map[string]any
	if err := json.Unmarshal(yamlNodeAsJSON(pages, collectSettingsNodeIDs(pages).ids), &parsed); err != nil {
		t.Fatal(err)
	}
	return parsed
}

func updateSettingsTestPages(t *testing.T, contents string, pages any) string {
	t.Helper()
	encoded, err := json.Marshal(pages)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := updateSettingsYAML([]byte(contents), map[string]json.RawMessage{"pages": encoded})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newConfigFromYAML(updated); err != nil {
		t.Fatalf("updated config is invalid: %v\n%s", err, updated)
	}
	return string(updated)
}

func TestSettingsReorderingPagesKeepsCommentsAndAliases(t *testing.T) {
	pages := settingsTestPages(t, settingsTestConfig)
	slices.Reverse(pages)
	updated := updateSettingsTestPages(t, settingsTestConfig, pages)

	for _, expected := range []string{"# Shared list", "# photos", "# first page", "# every container", "sites: *services"} {
		if !strings.Contains(updated, expected) {
			t.Errorf("expected %q to be kept in:\n%s", expected, updated)
		}
	}
	if strings.Index(updated, "name: All") > strings.Index(updated, "name: Most Used") {
		t.Errorf("pages were not reordered:\n%s", updated)
	}
	if strings.Contains(updated, settingsNodeIDKey) {
		t.Errorf("IDs were written to the config:\n%s", updated)
	}
}

func TestSettingsChangingAliasedValueDoesNotAffectOthers(t *testing.T) {
	// The anchor is inside of the pages here, so changing the first widget would also change the second
	contents := strings.Replace(settingsTestConfig, "sites: *services", "sites: &sites\n              - title: Immich\n                url: http://10.0.0.1:2283", 1)
	contents = strings.Replace(contents, "sites: *services", "sites: *sites", 1)

	pages := settingsTestPages(t, contents)
	site := func(pages []map[string]any, page, widget int) map[string]any {
		column := pages[page]["columns"].([]any)[0].(map[string]any)
		return column["widgets"].([]any)[widget].(map[string]any)["sites"].([]any)[0].(map[string]any)
	}
	site(pages, 0, 0)["title"] = "Changed"

	result := settingsTestPages(t, updateSettingsTestPages(t, contents, pages))
	if title := site(result, 0, 0)["title"]; title != "Changed" {
		t.Errorf("expected the first widget to be changed, got %v", title)
	}
	if title := site(result, 1, 1)["title"]; title != "Immich" {
		t.Errorf("expected the second widget to stay the same, got %v", title)
	}
}

func TestSettingsStringsStayStrings(t *testing.T) {
	for _, value := range []string{
		"", "true", "123", "1.5", "null", "~", "# no", "a: b", "- x", "*x", "&x", "${VAR}", " padded ", "2024-01-01",
		"line\nbreak", "line\nbreak\n", "\n leading", "tab\tand\nline", "trailing \nspace", "emoji 🐦", "yes", "0x10", "\"q\"",
	} {
		encoded, _ := json.Marshal(map[string]string{"logo-text": value})
		updated, err := updateSettingsYAML([]byte(settingsTestConfig), map[string]json.RawMessage{"branding": encoded})
		if err != nil {
			t.Errorf("%q: %v", value, err)
			continue
		}
		_, root, err := parseSettingsYAML(updated)
		if err != nil {
			t.Errorf("%q: %v", value, err)
			continue
		}
		if got := yamlMapValue(yamlMapValue(root, "branding"), "logo-text"); got.Value != value || got.ShortTag() != "!!str" {
			t.Errorf("expected %q, got %q with tag %s", value, got.Value, got.ShortTag())
		}
	}
}

func testContainer(name, state string, labels dockerContainerLabels, ports ...dockerContainerPort) dockerContainerJsonResponse {
	if labels == nil {
		labels = dockerContainerLabels{}
	}
	return dockerContainerJsonResponse{Names: []string{"/" + name}, State: state, Labels: labels, Ports: ports}
}

func TestContainerLinks(t *testing.T) {
	tcp := func(private, public uint16) dockerContainerPort {
		return dockerContainerPort{IP: "0.0.0.0", PrivatePort: private, PublicPort: public, Type: "tcp"}
	}
	labelled := dockerContainerLabels{dockerContainerLabelURL: "http://label"}

	tests := []struct {
		name      string
		address   string
		override  containerOverride
		container dockerContainerJsonResponse
		want      string
	}{
		{"published port", "10.0.0.1", containerOverride{}, testContainer("a", "running", nil, tcp(80, 8080)), "http://10.0.0.1:8080"},
		{"address of the viewer", "", containerOverride{}, testContainer("a", "running", nil, tcp(80, 8080)), "http://" + autoHostPlaceholder + ":8080"},
		{"IPv6", "fd00::1", containerOverride{}, testContainer("a", "running", nil, tcp(80, 8080)), "http://[fd00::1]:8080"},
		{"skips torrent port", "h", containerOverride{}, testContainer("a", "running", nil, tcp(6881, 6881), tcp(8085, 8085)), "http://h:8085"},
		{"database has no link", "h", containerOverride{}, testContainer("a", "running", nil, tcp(5432, 5432)), ""},
		{"not published", "h", containerOverride{}, testContainer("a", "running", nil, tcp(80, 0)), ""},
		{"https", "h", containerOverride{}, testContainer("a", "running", nil, tcp(8443, 9000)), "https://h:9000"},
		{"label", "h", containerOverride{}, testContainer("a", "running", labelled, tcp(80, 8080)), "http://label"},
		{"port over label", "h", containerOverride{Link: "port", Path: "admin"}, testContainer("a", "running", labelled, tcp(80, 8080)), "http://h:8080/admin"},
		{"chosen port", "h", containerOverride{Link: "port", Port: 81}, testContainer("a", "running", nil, tcp(80, 80), tcp(81, 81)), "http://h:81"},
		{"custom", "h", containerOverride{Link: "custom", URL: "https://{host}/x"}, testContainer("a", "running", labelled), "https://h/x"},
		{"none", "h", containerOverride{Link: "none"}, testContainer("a", "running", labelled, tcp(80, 80)), ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			settings := &containerSettings{ServerAddress: test.address, Containers: map[string]containerOverride{"a": test.override}}
			if got := settings.linkForContainer(&test.container); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestContainerStacking(t *testing.T) {
	str := func(s string) *string { return &s }
	override := func(parent string) containerOverride { return containerOverride{Parent: &parent} }

	containers := func() []dockerContainerJsonResponse {
		return []dockerContainerJsonResponse{
			testContainer("server", "running", dockerContainerLabels{dockerContainerLabelID: "immich"}),
			testContainer("redis", "running", dockerContainerLabels{dockerContainerLabelParent: "immich"}),
			testContainer("db", "exited", nil),
			testContainer("app", "running", nil),
		}
	}

	tests := []struct {
		name                     string
		containers               map[string]containerOverride
		runningOnly, stoppedOnly bool
		want                     string
	}{
		{"labels", nil, false, false, "server[redis] db app"},
		{"under a container with an ID label", map[string]containerOverride{"db": override("server")}, false, false, "server[redis db] app"},
		{"under a container without labels", map[string]containerOverride{"db": override("app")}, false, false, "server[redis] app[db]"},
		{"unstacked", map[string]containerOverride{"redis": override("")}, false, false, "server redis db app"},
		{"nested stacks get flattened", map[string]containerOverride{"server": override("app")}, false, false, "db app[server redis]"},
		{"loop", map[string]containerOverride{"db": override("app"), "app": override("db")}, false, false, "server[redis] db app"},
		{"missing parent", map[string]containerOverride{"db": override("gone")}, false, false, "server[redis] db app"},
		{"parent filtered out", map[string]containerOverride{"db": override("server")}, false, true, "db"},
		{"child filtered out", map[string]containerOverride{"db": override("server")}, true, false, "server[redis] app"},
		{"hidden parent", map[string]containerOverride{"server": {Hide: new(bool)}, "db": {Name: str("Database")}}, false, false, "server[redis] Database app"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			list := containers()
			(&containerSettings{Containers: test.containers}).applyTo(list)
			parents, children := groupDockerContainerChildren(filterDockerContainersByState(list, test.runningOnly, test.stoppedOnly), false, "")

			var got []string
			for i := range parents {
				name := deriveDockerContainerName(&parents[i], false)
				var childNames []string
				for _, child := range children[parents[i].Labels[dockerContainerLabelID]] {
					childNames = append(childNames, child.name())
				}
				if len(childNames) > 0 {
					name += "[" + strings.Join(childNames, " ") + "]"
				}
				got = append(got, name)
			}

			if strings.Join(got, " ") != test.want {
				t.Errorf("got %q, want %q", strings.Join(got, " "), test.want)
			}
		})
	}
}

func TestSettingsAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "glance.yml")
	if err := createDefaultConfigIfMissing(path); err != nil {
		t.Fatal(err)
	}
	server := newAppServer(path)
	contents, _, err := parseYAMLIncludes(path)
	if err != nil {
		t.Fatal(err)
	}
	// Use any free port
	if err := server.apply([]byte(string(contents) + "\nserver:\n  host: 127.0.0.1\n  port: 0\n")); err != nil {
		t.Fatal(err)
	}
	defer server.http.Close()

	request := func(method, path, body string, headers ...string) (int, string) {
		r := httptest.NewRequest(method, "http://glance"+path, strings.NewReader(body))
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	// The config on disk doesn't have the test's address
	server.http.Addr = ":8080"

	var state settingsResponse
	code, body := request("GET", "/api/settings", "")
	if code != 200 || json.Unmarshal([]byte(body), &state) != nil {
		t.Fatalf("unexpected response: %d %s", code, body)
	}

	update := func(config string) string { return `{"revision":"` + state.Revision + `","config":` + config + `}` }
	valid := update(`{"pages":[{"name":"New","columns":[{"size":"full","widgets":[]}]}]}`)

	if code, body := request("PUT", "/api/settings", valid, "Origin", "http://evil.example"); code != http.StatusForbidden {
		t.Errorf("cross-origin request was not rejected: %d %s", code, body)
	}

	before, _ := os.ReadFile(path)
	for _, invalid := range []string{`{"pages":[]}`, `{"home-page":"nope"}`, `{"theme":{"primary-color":"x"}}`} {
		if code, body := request("PUT", "/api/settings", update(invalid)); code != http.StatusBadRequest {
			t.Errorf("invalid config was not rejected: %d %s", code, body)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("invalid config was written")
	}

	if code, body := request("PUT", "/api/settings", valid); code != 200 {
		t.Fatalf("update failed: %d %s", code, body)
	}
	if code, _ := request("GET", "/new", ""); code != 200 {
		t.Errorf("new page is not available: %d", code)
	}
	if code, _ := request("PUT", "/api/settings", valid); code != http.StatusConflict {
		t.Errorf("expected outdated revision to be rejected, got %d", code)
	}

	if code, body := request("POST", "/api/settings/users", `{"username":"admin","password":"hunter22"}`); code != 200 {
		t.Fatalf("adding user failed: %d %s", code, body)
	}
	for _, path := range []string{"/api/settings", "/api/settings/containers"} {
		if code, _ := request("GET", path, ""); code != http.StatusUnauthorized {
			t.Errorf("%s is accessible without logging in: %d", path, code)
		}
	}
	if code, _ := request("PUT", "/api/settings/raw", `{}`); code != http.StatusUnauthorized {
		t.Errorf("config can be changed without logging in: %d", code)
	}
	if code, body := request("POST", "/api/authenticate", `{"username":"admin","password":"hunter22"}`, "Content-Type", "application/json"); code != 200 {
		t.Errorf("could not log in: %d %s", code, body)
	}
}
