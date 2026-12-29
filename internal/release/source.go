package release

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CheckoutCommit reads the checked-out Git revision without requiring a git executable.
func CheckoutCommit(dir string) (string, error) {
	_, gitdir, err := lookupGitDir(dir)
	if err != nil {
		return "", err
	}
	return readCheckoutHead(gitdir)
}

// lookupGitDir returns the work tree root containing dir and its Git directory.
func lookupGitDir(dir string) (string, string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	for {
		dot := filepath.Join(dir, ".git")
		info, err := os.Stat(dot)
		if err == nil {
			gitdir := dot
			if !info.IsDir() {
				data, err := os.ReadFile(dot)
				if err != nil {
					return "", "", err
				}
				raw := strings.TrimSpace(string(data))
				if !strings.HasPrefix(raw, "gitdir: ") {
					return "", "", fmt.Errorf("invalid .git file")
				}
				gitdir = strings.TrimSpace(strings.TrimPrefix(raw, "gitdir: "))
				if !filepath.IsAbs(gitdir) {
					gitdir = filepath.Join(dir, gitdir)
				}
			}
			return dir, gitdir, nil
		}
		if !os.IsNotExist(err) {
			return "", "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", "", fmt.Errorf("no Git checkout found")
}

func readCheckoutHead(gitdir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(gitdir, "HEAD"))
	if err != nil {
		return "", err
	}
	head := strings.TrimSpace(string(data))
	if !strings.HasPrefix(head, "ref: ") {
		if !commitPattern.MatchString(head) {
			return "", fmt.Errorf("invalid detached HEAD")
		}
		return strings.ToLower(head), nil
	}
	ref := strings.TrimPrefix(head, "ref: ")
	if !strings.HasPrefix(ref, "refs/") || strings.Contains(ref, "..") || strings.ContainsAny(ref, "\\\x00\r\n") {
		return "", fmt.Errorf("invalid HEAD ref")
	}
	dirs, err := checkoutGitDirs(gitdir)
	if err != nil {
		return "", err
	}
	for _, d := range dirs {
		data, err := os.ReadFile(filepath.Join(d, filepath.FromSlash(ref)))
		if err == nil {
			sha := strings.TrimSpace(string(data))
			if !commitPattern.MatchString(sha) {
				return "", fmt.Errorf("invalid Git ref %s", ref)
			}
			return strings.ToLower(sha), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
	}
	for _, d := range dirs {
		f, err := os.Open(filepath.Join(d, "packed-refs"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) == 2 && fields[1] == ref && commitPattern.MatchString(fields[0]) {
				f.Close()
				return strings.ToLower(fields[0]), nil
			}
		}
		err = scanner.Err()
		f.Close()
		if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("cannot resolve Git ref %s", ref)
}

func checkoutGitDirs(gitdir string) ([]string, error) {
	dirs := []string{gitdir}
	common, err := os.ReadFile(filepath.Join(gitdir, "commondir"))
	if err == nil {
		p := strings.TrimSpace(string(common))
		if !filepath.IsAbs(p) {
			p = filepath.Join(gitdir, p)
		}
		dirs = append(dirs, p)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return dirs, nil
}
