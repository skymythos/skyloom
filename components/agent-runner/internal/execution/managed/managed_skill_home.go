package managed

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func linkManagedSkillHomes(home, id, name, destination string) error {
	if !filepath.IsAbs(home) || !validManagedSkillName(name) {
		return errors.New("invalid managed Skill home or name")
	}
	root, err := openManagedSkillHome(home)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, directory := range []string{".codex", ".claude", filepath.Join(".pi", "agent"), ".dsh"} {
		skills := filepath.Join(directory, "skills")
		if err = makeManagedSkillDirectory(root, skills); err != nil {
			return err
		}
		if err = linkManagedSkillHome(root, home, skills, id, name, destination); err != nil {
			return err
		}
	}
	return nil
}

func openManagedSkillHome(home string) (*os.Root, error) {
	parent, err := os.OpenRoot(filepath.Dir(home))
	if errors.Is(err, os.ErrNotExist) {
		parent, err = openManagedSkillHome(filepath.Dir(home))
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = parent.Close() }()
	name := filepath.Base(home)
	if err = parent.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if info, statErr := parent.Lstat(name); statErr != nil || !info.IsDir() {
		return nil, errors.New("managed Skill home is not a directory")
	}
	return parent.OpenRoot(name)
}

func validManagedSkillName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && name != "." && !strings.ContainsAny(name, "/\\\x00")
}

func makeManagedSkillDirectory(root *os.Root, directory string) error {
	current := ""
	for part := range strings.SplitSeq(directory, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if err := root.Mkdir(current, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if info, err := root.Lstat(current); err != nil || !info.IsDir() {
			return errors.New("managed Skill directory is not a directory")
		}
	}
	return nil
}

func linkManagedSkillHome(root *os.Root, home, skills, id, name, destination string) error {
	link := filepath.Join(skills, name)
	target, err := root.Readlink(link)
	if errors.Is(err, os.ErrNotExist) {
		return root.Symlink(destination, link)
	}
	if err != nil {
		return fmt.Errorf("skill %s agent home path is not its managed link", id)
	}
	if target == destination || equivalentManagedSystemSkill(home, skills, name, target, destination) {
		return nil
	}
	return fmt.Errorf("skill %s agent home link changed", id)
}

func equivalentManagedSystemSkill(home, skills, name, installed, destination string) bool {
	if !filepath.IsAbs(installed) {
		installed = filepath.Join(home, skills, installed)
	}
	publishedSame, publishedErr := systemskills.EquivalentDirectory(name, destination)
	installedSame, installedErr := systemskills.EquivalentDirectory(name, installed)
	return publishedErr == nil && installedErr == nil && publishedSame && installedSame
}
