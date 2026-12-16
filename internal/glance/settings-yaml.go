package glance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// The settings page works with the config as JSON. What's in this file converts between the two in
// a way that keeps the order of properties and, for anything which hasn't been changed, retains
// the comments, anchors and formatting from the original file.

// Pages, columns and widgets get sent to the settings page with this additional property, it's what allows
// for them to be matched to what's in the file after they've been moved around
const settingsNodeIDKey = "$id"

var jsonNumberPattern = regexp.MustCompile(`^-?(0|[1-9]\d*)(\.\d+)?([eE][+-]?\d+)?$`)

type settingsNodeIDs struct {
	nodes []*yaml.Node
	ids   map[*yaml.Node]int
}

func (s *settingsNodeIDs) add(node *yaml.Node) {
	s.ids[node] = len(s.nodes)
	s.nodes = append(s.nodes, node)
}

func collectSettingsNodeIDs(pages *yaml.Node) *settingsNodeIDs {
	ids := &settingsNodeIDs{ids: make(map[*yaml.Node]int)}

	var collect func(list *yaml.Node)
	collect = func(list *yaml.Node) {
		if list == nil || list.Kind != yaml.SequenceNode {
			return
		}

		for _, item := range list.Content {
			if item.Kind != yaml.MappingNode {
				continue
			}

			ids.add(item)
			for _, key := range []string{"head-widgets", "columns", "widgets"} {
				collect(yamlMapValue(item, key))
			}
		}
	}

	collect(pages)
	return ids
}

func yamlMapValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}

	return nil
}

// Removes the property when value is nil
func setYAMLMapValue(node *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value != key {
			continue
		}

		if value == nil {
			node.Content = append(node.Content[:i:i], node.Content[i+2:]...)
		} else {
			node.Content[i+1] = value
		}
		return
	}

	if value != nil {
		node.Content = append(node.Content, newYAMLString(key), value)
	}
}

func newYAMLString(value string) *yaml.Node {
	node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}

	// These don't survive being written as a block
	if strings.Contains(value, "\n") && (strings.ContainsAny(value, "\t\r") || strings.TrimSpace(value) == "" ||
		strings.HasPrefix(value, " ") || strings.HasPrefix(value, "\n") || strings.Contains(value, " \n")) {
		node.Style = yaml.DoubleQuotedStyle
	}

	return node
}

func yamlMapEntries(node *yaml.Node) (keys []*yaml.Node, values []*yaml.Node) {
	explicit := make(map[string]bool)
	for i := 0; i+1 < len(node.Content); i += 2 {
		explicit[node.Content[i].Value] = true
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Tag != "!!merge" {
			keys, values = append(keys, key), append(values, value)
			continue
		}

		sources := []*yaml.Node{value}
		if value.Kind == yaml.SequenceNode {
			sources = value.Content
		}

		for _, source := range sources {
			if source.Kind == yaml.AliasNode {
				source = source.Alias
			}
			if source.Kind != yaml.MappingNode {
				continue
			}

			mergedKeys, mergedValues := yamlMapEntries(source)
			for j := range mergedKeys {
				if !explicit[mergedKeys[j].Value] {
					explicit[mergedKeys[j].Value] = true
					keys, values = append(keys, mergedKeys[j]), append(values, mergedValues[j])
				}
			}
		}
	}

	return keys, values
}

func writeJSONString(b *bytes.Buffer, value string) {
	encoded, _ := json.Marshal(value)
	b.Write(encoded)
}

// Leave ids as nil to not include them
func yamlToJSON(b *bytes.Buffer, node *yaml.Node, ids map[*yaml.Node]int) {
	if node == nil {
		b.WriteString("null")
		return
	}

	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			b.WriteString("null")
			return
		}
		yamlToJSON(b, node.Content[0], ids)
	case yaml.AliasNode:
		yamlToJSON(b, node.Alias, nil)
	case yaml.MappingNode:
		b.WriteByte('{')
		id, hasID := ids[node]
		if hasID {
			fmt.Fprintf(b, `"%s":%d`, settingsNodeIDKey, id)
		}
		keys, values := yamlMapEntries(node)
		for i := range keys {
			if i > 0 || hasID {
				b.WriteByte(',')
			}
			writeJSONString(b, keys[i].Value)
			b.WriteByte(':')
			yamlToJSON(b, values[i], ids)
		}
		b.WriteByte('}')
	case yaml.SequenceNode:
		b.WriteByte('[')
		for i, item := range node.Content {
			if i > 0 {
				b.WriteByte(',')
			}
			yamlToJSON(b, item, ids)
		}
		b.WriteByte(']')
	case yaml.ScalarNode:
		switch node.ShortTag() {
		case "!!null":
			b.WriteString("null")
		case "!!bool":
			var value bool
			if node.Decode(&value) != nil {
				writeJSONString(b, node.Value)
				return
			}
			b.WriteString(strconv.FormatBool(value))
		case "!!int", "!!float":
			if !jsonNumberPattern.MatchString(node.Value) {
				writeJSONString(b, node.Value)
				return
			}
			b.WriteString(node.Value)
		default:
			writeJSONString(b, node.Value)
		}
	default:
		b.WriteString("null")
	}
}

func yamlNodeAsJSON(node *yaml.Node, ids map[*yaml.Node]int) []byte {
	var b bytes.Buffer
	yamlToJSON(&b, node, ids)
	return b.Bytes()
}

func jsonToYAML(contents []byte) (*yaml.Node, error) {
	decoder := json.NewDecoder(bytes.NewReader(contents))
	decoder.UseNumber()

	var parse func(depth int) (*yaml.Node, error)
	parse = func(depth int) (*yaml.Node, error) {
		if depth > 100 {
			return nil, errors.New("nested too deeply")
		}

		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}

		switch value := token.(type) {
		case json.Delim:
			node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			if value == '{' {
				node.Kind, node.Tag = yaml.MappingNode, "!!map"
			}

			for decoder.More() {
				// The decoder also returns the keys of objects as tokens
				item, err := parse(depth + 1)
				if err != nil {
					return nil, err
				}
				node.Content = append(node.Content, item)
			}

			if _, err := decoder.Token(); err != nil {
				return nil, err
			}

			if len(node.Content) == 0 {
				node.Style = yaml.FlowStyle
			}

			return node, nil
		case string:
			return newYAMLString(value), nil
		case json.Number:
			tag := ternary(strings.ContainsAny(value.String(), ".eE"), "!!float", "!!int")
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value.String()}, nil
		case bool:
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(value)}, nil
		default:
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
		}
	}

	node, err := parse(0)
	if err != nil {
		return nil, err
	}

	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the end of the document")
	}

	return node, nil
}

// Takes the ID out of every object, returning which of the original nodes they belong to
func takeSettingsNodeIDs(node *yaml.Node, ids *settingsNodeIDs, origins map[*yaml.Node]*yaml.Node) {
	if node.Kind == yaml.MappingNode {
		if value := yamlMapValue(node, settingsNodeIDKey); value != nil {
			if id, err := strconv.Atoi(value.Value); err == nil && ids != nil && id >= 0 && id < len(ids.nodes) {
				origins[node] = ids.nodes[id]
			}
			setYAMLMapValue(node, settingsNodeIDKey, nil)
		}
	}

	for _, child := range node.Content {
		takeSettingsNodeIDs(child, ids, origins)
	}
}

type yamlMerger struct {
	ids     *settingsNodeIDs
	origins map[*yaml.Node]*yaml.Node
}

func (m *yamlMerger) equal(a, b *yaml.Node) bool {
	return bytes.Equal(yamlNodeAsJSON(a, nil), yamlNodeAsJSON(b, nil))
}

// Returns what should be used in place of old in order for it to have the value of updated
func (m *yamlMerger) merge(updated, old *yaml.Node) *yaml.Node {
	if origin, ok := m.origins[updated]; ok {
		old = origin
	}

	if old == nil {
		for i, child := range updated.Content {
			if updated.Kind == yaml.MappingNode && i%2 == 0 {
				continue
			}
			updated.Content[i] = m.merge(child, nil)
		}
		return updated
	}

	if m.equal(updated, old) {
		return old
	}

	if old.Kind != updated.Kind {
		return m.merge(updated, nil)
	}

	updated.HeadComment, updated.LineComment, updated.FootComment = old.HeadComment, old.LineComment, old.FootComment
	updated.Anchor = old.Anchor

	switch updated.Kind {
	case yaml.MappingNode:
		keys, values := yamlMapEntries(old)
		for i := 0; i+1 < len(updated.Content); i += 2 {
			var oldValue *yaml.Node
			for j := range keys {
				if keys[j].Value == updated.Content[i].Value {
					updated.Content[i], oldValue = keys[j], values[j]
					break
				}
			}
			updated.Content[i+1] = m.merge(updated.Content[i+1], oldValue)
		}
	case yaml.SequenceNode:
		used := make(map[*yaml.Node]bool)
		for i, item := range updated.Content {
			var oldItem *yaml.Node

			if _, hasOrigin := m.origins[item]; !hasOrigin {
				for _, candidate := range old.Content {
					if !used[candidate] && m.equal(item, candidate) {
						oldItem = candidate
						break
					}
				}

				if oldItem == nil && len(old.Content) == len(updated.Content) && !used[old.Content[i]] {
					// Something with an ID would've been sent back with it, so this has to be a different item
					if _, hasID := m.ids.ids[old.Content[i]]; !hasID {
						oldItem = old.Content[i]
					}
				}

				used[oldItem] = true
			}

			updated.Content[i] = m.merge(item, oldItem)
		}
	}

	return updated
}

func expandYAMLAliases(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		expanded := expandYAMLAliases(node.Alias)
		expanded.HeadComment, expanded.LineComment, expanded.FootComment = node.HeadComment, node.LineComment, node.FootComment
		return expanded
	}

	expanded := *node
	expanded.Anchor = ""
	expanded.Content = nil

	if node.Kind == yaml.MappingNode {
		keys, values := yamlMapEntries(node)
		for i := range keys {
			expanded.Content = append(expanded.Content, expandYAMLAliases(keys[i]), expandYAMLAliases(values[i]))
		}
	} else {
		for _, child := range node.Content {
			expanded.Content = append(expanded.Content, expandYAMLAliases(child))
		}
	}

	return &expanded
}

func encodeYAML(node *yaml.Node) ([]byte, error) {
	var b bytes.Buffer
	encoder := yaml.NewEncoder(&b)
	encoder.SetIndent(2)
	if err := encoder.Encode(node); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func parseSettingsYAML(contents []byte) (document *yaml.Node, root *yaml.Node, err error) {
	// Both ways of including files work the same but only one of them is something YAML libraries preserve
	contents = configIncludePattern.ReplaceAllFunc(contents, func(match []byte) []byte {
		return bytes.Replace(match, []byte("!include:"), []byte("$include:"), 1)
	})

	document = &yaml.Node{}
	if err := yaml.Unmarshal(contents, document); err != nil {
		return nil, nil, err
	}

	if len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("config is not a YAML object")
	}

	return document, document.Content[0], nil
}

// Replaces top level properties of the config, those with a null value get removed
func updateSettingsYAML(contents []byte, changes map[string]json.RawMessage) ([]byte, error) {
	document, root, err := parseSettingsYAML(contents)
	if err != nil {
		return nil, err
	}

	ids := collectSettingsNodeIDs(yamlMapValue(root, "pages"))
	expected := make(map[string][]byte, len(changes))

	for _, key := range settingsConfigKeys {
		change, ok := changes[key]
		if !ok {
			continue
		}

		updated, err := jsonToYAML(change)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}

		if updated.Tag == "!!null" {
			setYAMLMapValue(root, key, nil)
			expected[key] = []byte("null")
			continue
		}

		merger := &yamlMerger{ids: ids, origins: make(map[*yaml.Node]*yaml.Node)}
		takeSettingsNodeIDs(updated, ids, merger.origins)
		expected[key] = yamlNodeAsJSON(updated, nil)
		setYAMLMapValue(root, key, merger.merge(updated, yamlMapValue(root, key)))
	}

	// Changing something that has an anchor would also change everything that refers to it, and removing
	// it leaves behind references to nothing. When that happens write out the referenced values in full.
	for _, document := range []func() *yaml.Node{
		func() *yaml.Node { return document },
		func() *yaml.Node { return expandYAMLAliases(document) },
	} {
		encoded, err := encodeYAML(document())
		if err != nil {
			return nil, err
		}

		if _, root, err := parseSettingsYAML(encoded); err == nil {
			matches := true
			for key := range expected {
				if !bytes.Equal(yamlNodeAsJSON(yamlMapValue(root, key), nil), expected[key]) {
					matches = false
				}
			}
			if matches {
				return encoded, nil
			}
		}
	}

	return nil, errors.New("could not safely write these changes to the config file, try making them through the config editor")
}
