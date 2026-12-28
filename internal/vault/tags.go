package vault

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

const registryPath = "tags.yaml"

var (
	ErrTagInput    = errors.New("enter a valid tag name, description, or alias")
	ErrTagConflict = errors.New("choose a registered tag and an available name or alias")
	ErrTagStale    = errors.New("tag data changed on disk; close the dialog and try again")
	ErrTagRegistry = errors.New("tags.yaml must be a regular YAML file with a valid tags list")
	tagName        = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

type TagEntry struct {
	Name        string   `yaml:"name" json:"name"`
	Description string   `yaml:"description" json:"description"`
	Aliases     []string `yaml:"aliases" json:"aliases"`
}

func yamlField(node *yaml.Node, name string) *yaml.Node {
	if node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == name {
				return node.Content[i+1]
			}
		}
	}
	return nil
}

func (v *Vault) readTagRegistry() (raw []byte, doc, list *yaml.Node, tags []TagEntry, err error) {
	info, err := v.Lstat(registryPath)
	if errors.Is(err, fs.ErrNotExist) {
		doc = new(yaml.Node)
		if err := yaml.Unmarshal([]byte("tags: []\n"), doc); err != nil {
			return nil, nil, nil, nil, err
		}
		return nil, doc, yamlField(doc.Content[0], "tags"), []TagEntry{}, nil
	}
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, nil, nil, ErrTagRegistry
	}
	raw, err = v.ReadFile(registryPath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	doc = new(yaml.Node)
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(doc) != nil || decoder.Decode(new(yaml.Node)) != io.EOF || len(doc.Content) != 1 {
		return nil, nil, nil, nil, ErrTagRegistry
	}
	list = yamlField(doc.Content[0], "tags")
	var decoded struct {
		Tags []TagEntry `yaml:"tags"`
	}
	if list == nil || list.Kind != yaml.SequenceNode || doc.Decode(&decoded) != nil {
		return nil, nil, nil, nil, ErrTagRegistry
	}
	seen := map[string]bool{}
	for i, tag := range decoded.Tags {
		key := strings.ToLower(tag.Name)
		if tag.Name == "" || seen[key] || yamlField(list.Content[i], "name") == nil {
			return nil, nil, nil, nil, ErrTagRegistry
		}
		seen[key] = true
		if tag.Aliases == nil {
			decoded.Tags[i].Aliases = []string{}
		}
	}
	return raw, doc, list, decoded.Tags, nil
}

func tagIndex(tags []TagEntry, name string) int {
	for i, tag := range tags {
		if tag.Name == name {
			return i
		}
	}
	return -1
}

func tagNameTaken(tags []TagEntry, name string) bool {
	for _, tag := range tags {
		if strings.EqualFold(tag.Name, name) {
			return true
		}
		for _, alias := range tag.Aliases {
			if strings.EqualFold(alias, name) {
				return true
			}
		}
	}
	return false
}

func validTagText(value string, maxBytes int) bool {
	return value != "" && len(value) <= maxBytes && !strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}

func validTagName(value string) bool { return len(value) <= 80 && tagName.MatchString(value) }

// AddTag creates a registry entry or adds an alias to an existing entry.
// The caller serializes writes and supplies the registry revision from the tag list.
func (v *Vault) AddTag(action, name, value, revision string) error {
	raw, doc, list, tags, err := v.readTagRegistry()
	if err != nil {
		return err
	}
	if Revision(raw) != revision {
		return ErrTagStale
	}
	if doc.Content[0].Anchor != "" || list.Anchor != "" {
		return ErrTagRegistry
	}
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	switch action {
	case "create":
		if !validTagName(name) || !validTagText(value, 512) {
			return ErrTagInput
		}
		if tagNameTaken(tags, name) {
			return ErrTagConflict
		}
		var entry yaml.Node
		if err := entry.Encode(TagEntry{Name: name, Description: value, Aliases: []string{}}); err != nil {
			return err
		}
		list.Style &^= yaml.FlowStyle
		list.Content = append(list.Content, &entry)
	case "alias":
		if !validTagText(value, 128) {
			return ErrTagInput
		}
		i := tagIndex(tags, name)
		if i == -1 || tagNameTaken(tags, value) {
			return ErrTagConflict
		}
		entry := list.Content[i]
		if entry.Anchor != "" {
			return ErrTagRegistry
		}
		aliases := yamlField(entry, "aliases")
		if aliases == nil {
			aliases = &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
			entry.Content = append(entry.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "aliases"}, aliases)
		} else if aliases.Kind != yaml.SequenceNode || aliases.Anchor != "" {
			return ErrTagRegistry
		}
		var alias yaml.Node
		if err := alias.Encode(value); err != nil {
			return err
		}
		aliases.Content = append(aliases.Content, &alias)
	default:
		return ErrTagInput
	}
	var updated bytes.Buffer
	encoder := yaml.NewEncoder(&updated)
	encoder.SetIndent(2)
	if err := errors.Join(encoder.Encode(doc), encoder.Close()); err != nil {
		return err
	}
	if raw != nil {
		data := updated.Bytes()
		if bytes.Contains(raw, []byte("\r\n")) && !bytes.Contains(bytes.ReplaceAll(raw, []byte("\r\n"), nil), []byte("\n")) {
			data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
		}
		err := v.moveFile(Bookmark{Path: registryPath, Revision: revision}, registryPath, func([]byte) ([]byte, error) {
			return data, nil
		})
		if errors.Is(err, ErrMoveConflict) {
			return ErrTagStale
		}
		return err
	}
	temp := ".whiskers-tags-" + rand.Text()
	file, err := v.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer v.Remove(temp)
	_, err = file.Write(updated.Bytes())
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := v.Link(temp, registryPath); errors.Is(err, fs.ErrExist) {
		return ErrTagStale
	} else if err != nil {
		return err
	}
	v.wrote(registryPath, nil)
	return nil
}
