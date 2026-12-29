package vault

import (
	"crypto/rand"
	"errors"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	ErrCollectionName     = errors.New("use a lowercase collection name with letters, digits, and single hyphens")
	ErrCollectionBoundary = errors.New("enter a non-heading filing boundary on one line")
	ErrCollectionTrash    = errors.New("restore bookmarks from this collection and its children before renaming")
	collectionLeaf        = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

type CollectionPreview struct {
	Boundary string   `json:"boundary"`
	Revision string   `json:"revision"`
	Children []string `json:"children"`
}

func userCollection(data Snapshot, name string) bool {
	return slices.ContainsFunc(data.Collections, func(c Collection) bool { return c.Kind == "user" && c.Name == name })
}

func withinCollection(name, parent string) bool {
	return name == parent || strings.HasPrefix(name, parent+"/")
}

func filingBoundary(text string) (start, end int, boundary string) {
	for line := range strings.SplitSeq(text, "\n") {
		plain := strings.TrimSpace(line)
		if plain != "" && !strings.HasPrefix(plain, "#") {
			return start, start + len(strings.TrimSuffix(line, "\r")), plain
		}
		start += len(line) + 1
	}
	return len(text), len(text), ""
}

// collectionHeading returns the display name of a collection: the first level-one README heading.
func collectionHeading(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if heading, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok {
			return strings.TrimSpace(heading)
		}
	}
	return ""
}

func validBoundary(value string) bool {
	return value != "" && !strings.HasPrefix(value, "#") && !strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}

func collectionDetails(data Snapshot, name string, raw []byte) CollectionPreview {
	result := CollectionPreview{Children: []string{}}
	_, _, result.Boundary = filingBoundary(string(raw))
	for _, c := range data.Collections {
		if c.Kind == "user" && c.Name != name && withinCollection(c.Name, name) {
			result.Children = append(result.Children, c.Name)
		}
	}
	// Include the previewed child paths without changing any child files.
	result.Revision = Revision([]byte(Revision(raw) + "\x00" + strings.Join(result.Children, "\x00")))
	return result
}

func (v *Vault) collectionReadme(data Snapshot, name string) ([]byte, error) {
	if !userCollection(data, name) {
		return nil, ErrMoveConflict
	}
	readme := path.Join(name, "README.md")
	if info, err := v.Lstat(readme); err != nil || !info.Mode().IsRegular() {
		return nil, ErrMoveConflict
	}
	return v.ReadFile(readme)
}

// PreviewCollection reads the boundary and child paths under the caller's vault lock.
func (v *Vault) PreviewCollection(name string) (CollectionPreview, error) {
	data, err := v.List()
	if err != nil {
		return CollectionPreview{}, err
	}
	raw, err := v.collectionReadme(data, name)
	if err != nil {
		return CollectionPreview{}, err
	}
	return collectionDetails(data, name, raw), nil
}

// CreateCollection publishes a new collection with a README. The caller serializes writes.
func (v *Vault) CreateCollection(parent, leaf, boundary string) (string, error) {
	if !collectionLeaf.MatchString(leaf) || leaf == "outputs" || len(leaf) > 255 {
		return "", ErrCollectionName
	}
	if !validBoundary(boundary) {
		return "", ErrCollectionBoundary
	}
	if parent != "." {
		data, err := v.List()
		if err != nil {
			return "", err
		}
		if _, err := v.collectionReadme(data, parent); err != nil {
			return "", err
		}
	}
	root, err := v.OpenRoot(parent)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	stage := ".whiskers-collection-" + rand.Text()
	if err := root.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	defer root.Remove(stage)
	readme := path.Join(stage, "README.md")
	defer root.Remove(readme)
	file, err := root.OpenFile(readme, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, err = file.WriteString("# " + leaf + "\n\n" + boundary + "\n")
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	if err := renameCollectionExclusive(dir, stage, leaf); err != nil {
		return "", err
	}
	v.madeDir(path.Join(parent, leaf))
	v.wrote(path.Join(parent, leaf, "README.md"), nil)
	return path.Join(parent, leaf), nil
}

// RenameCollection renames the directory and its subtree without changing file contents.
// The caller serializes writes.
func (v *Vault) RenameCollection(name, revision, leaf string) (string, error) {
	if !collectionLeaf.MatchString(leaf) || leaf == "outputs" || len(leaf) > 255 {
		return "", ErrCollectionName
	}
	data, err := v.List()
	if err != nil {
		return "", err
	}
	raw, err := v.collectionReadme(data, name)
	if err != nil {
		return "", err
	}
	if collectionDetails(data, name, raw).Revision != revision || leaf == path.Base(name) {
		return "", ErrMoveConflict
	}
	for _, b := range data.Bookmarks {
		if b.Kind == "trash" && withinCollection(b.TrashedFrom, name) {
			return "", ErrCollectionTrash
		}
	}
	parent := path.Dir(name)
	dir, err := v.Open(parent)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	current, err := v.collectionReadme(data, name)
	if err != nil {
		return "", err
	}
	if string(raw) != string(current) {
		return "", ErrMoveConflict
	}
	records, err := v.filesUnder(name)
	if err != nil {
		return "", err
	}
	if err := renameCollectionExclusive(dir, path.Base(name), leaf); err != nil {
		return "", err
	}
	v.renamed(name, path.Join(parent, leaf), records)
	return path.Join(parent, leaf), nil
}

// EditCollectionBoundary changes only the filing boundary line. The caller serializes writes.
func (v *Vault) EditCollectionBoundary(name, revision, boundary string) error {
	if !validBoundary(boundary) {
		return ErrCollectionBoundary
	}
	data, err := v.List()
	if err != nil {
		return err
	}
	raw, err := v.collectionReadme(data, name)
	if err != nil {
		return err
	}
	if collectionDetails(data, name, raw).Revision != revision {
		return ErrMoveConflict
	}
	text := string(raw)
	start, end, previous := filingBoundary(text)
	if previous == boundary {
		return nil
	}
	updated := text[:start] + boundary + text[end:]
	if previous == "" {
		eol := "\n"
		if strings.Contains(text, "\r\n") {
			eol = "\r\n"
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += eol
		}
		updated = text + boundary + eol
	}
	readme := path.Join(name, "README.md")
	return v.moveFile(Bookmark{Path: readme, Revision: Revision(raw)}, readme, func([]byte) ([]byte, error) {
		return []byte(updated), nil
	})
}
