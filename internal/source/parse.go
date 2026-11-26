package source

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	TypeGit   = "git"
	TypeLocal = "local"
)

var (
	idPattern       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	invalidIDChars  = regexp.MustCompile(`[^a-z0-9._-]+`)
	scpStylePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+@[a-zA-Z0-9._-]+:.+$`)
)

// Spec describes a parsed plugin source before installation.
type Spec struct {
	Type      string
	URL       string
	LocalPath string
	Ref       string
	Subdir    string
	DefaultID string
}

// Parse normalizes a plugin source string (GitHub shorthand, Git URL, GitHub /tree/ URL, or local directory)
// and applies any explicit ref or subdir overrides.
func Parse(raw, explicitRef, explicitSubdir string) (Spec, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Spec{}, fmt.Errorf("empty source")
	}

	cleanedSubdir, err := CleanSubdir(explicitSubdir)
	if err != nil {
		return Spec{}, err
	}

	if isExplicitLocal(raw) || isExistingLocalDir(raw) {
		if explicitRef != "" {
			return Spec{}, fmt.Errorf("--ref cannot be used with a local directory source")
		}
		absPath, err := resolveLocalPath(raw)
		if err != nil {
			return Spec{}, err
		}
		target := absPath
		if cleanedSubdir != "" {
			target = filepath.Join(absPath, filepath.FromSlash(cleanedSubdir))
			info, err := os.Stat(target)
			if err != nil {
				return Spec{}, fmt.Errorf("local subdir %q: %w", cleanedSubdir, err)
			}
			if !info.IsDir() {
				return Spec{}, fmt.Errorf("local subdir %q is not a directory", target)
			}
		}
		return Spec{
			Type:      TypeLocal,
			LocalPath: absPath,
			Subdir:    cleanedSubdir,
			DefaultID: SanitizeID(filepath.Base(target)),
		}, nil
	}

	var spec Spec
	spec.Type = TypeGit

	switch {
	case strings.HasPrefix(raw, "github:"):
		trimmed := strings.TrimPrefix(raw, "github:")
		s, err := parseGitHubShorthand(trimmed)
		if err != nil {
			return Spec{}, err
		}
		spec = s

	case strings.Contains(raw, "://"):
		s, err := parseURL(raw)
		if err != nil {
			return Spec{}, err
		}
		spec = s

	case scpStylePattern.MatchString(raw):
		repoPart := raw
		colonIdx := strings.IndexByte(raw, ':')
		pathPart := strings.TrimSuffix(raw[colonIdx+1:], "/")
		base := path.Base(pathPart)
		spec = Spec{
			Type:      TypeGit,
			URL:       repoPart,
			DefaultID: SanitizeID(base),
		}

	default:
		s, err := parseGitHubShorthand(raw)
		if err != nil {
			return Spec{}, err
		}
		spec = s
	}

	if explicitRef != "" {
		spec.Ref = explicitRef
	}
	if cleanedSubdir != "" {
		spec.Subdir = cleanedSubdir
		spec.DefaultID = SanitizeID(path.Base(cleanedSubdir))
	}
	return spec, nil
}

func isExplicitLocal(raw string) bool {
	return raw == "." ||
		raw == ".." ||
		strings.HasPrefix(raw, "/") ||
		strings.HasPrefix(raw, "./") ||
		strings.HasPrefix(raw, "../") ||
		raw == "~" ||
		strings.HasPrefix(raw, "~/")
}

func isExistingLocalDir(raw string) bool {
	if strings.Contains(raw, "://") || strings.HasPrefix(raw, "github:") || scpStylePattern.MatchString(raw) {
		return false
	}
	info, err := os.Stat(raw)
	return err == nil && info.IsDir()
}

func resolveLocalPath(raw string) (string, error) {
	p := raw
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if p == "~" {
			p = home
		} else {
			p = filepath.Join(home, p[2:])
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", raw, err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("local source %q: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("local source %q is not a directory", abs)
	}
	return abs, nil
}

func parseGitHubShorthand(raw string) (Spec, error) {
	repoSpec := strings.TrimSuffix(raw, "/")
	var ref string
	if at := strings.IndexByte(repoSpec, '@'); at >= 0 {
		ref = repoSpec[at+1:]
		repoSpec = repoSpec[:at]
		if ref == "" {
			return Spec{}, fmt.Errorf("empty ref after '@' in %q", raw)
		}
	}

	parts := strings.Split(repoSpec, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.ContainsAny(repoSpec, " \t\r\n") {
		return Spec{}, fmt.Errorf("unsupported plugin source %q (expected owner/repo, git URL, or local directory)", raw)
	}
	owner := parts[0]
	repo := strings.TrimSuffix(parts[1], ".git")
	if repo == "" {
		return Spec{}, fmt.Errorf("invalid repository name in %q", raw)
	}

	return Spec{
		Type:      TypeGit,
		URL:       fmt.Sprintf("https://github.com/%s/%s.git", owner, repo),
		Ref:       ref,
		DefaultID: SanitizeID(repo),
	}, nil
}

func parseURL(raw string) (Spec, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Spec{}, fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	if u.Scheme == "" {
		return Spec{}, fmt.Errorf("missing URL scheme in %q", raw)
	}

	if strings.EqualFold(u.Host, "github.com") {
		segs := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(segs) >= 2 && segs[0] != "" && segs[1] != "" {
			owner := segs[0]
			repo := strings.TrimSuffix(segs[1], ".git")
			cloneURL := fmt.Sprintf("https://github.com/%s/%s.git", owner, repo)
			spec := Spec{
				Type:      TypeGit,
				URL:       cloneURL,
				DefaultID: SanitizeID(repo),
			}
			if len(segs) >= 4 && segs[2] == "tree" {
				spec.Ref = segs[3]
				if len(segs) > 4 {
					sub, subErr := CleanSubdir(strings.Join(segs[4:], "/"))
					if subErr != nil {
						return Spec{}, subErr
					}
					spec.Subdir = sub
					if sub != "" {
						spec.DefaultID = SanitizeID(path.Base(sub))
					}
				}
			}
			return spec, nil
		}
	}

	trimmedPath := strings.TrimSuffix(u.Path, "/")
	base := path.Base(trimmedPath)
	if base == "" || base == "/" || base == "." {
		base = "plugin"
	}
	return Spec{
		Type:      TypeGit,
		URL:       raw,
		DefaultID: SanitizeID(base),
	}, nil
}

// CleanSubdir validates and normalizes a repository-relative subdirectory path.
func CleanSubdir(subdir string) (string, error) {
	subdir = strings.TrimSpace(subdir)
	if subdir == "" {
		return "", nil
	}
	if filepath.IsAbs(subdir) || strings.HasPrefix(subdir, "/") {
		return "", fmt.Errorf("subdir %q must be relative", subdir)
	}
	slash := filepath.ToSlash(subdir)
	cleaned := path.Clean(slash)
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("subdir %q escapes repository root", subdir)
	}
	return cleaned, nil
}

// ValidateID checks that a plugin ID is safe as a single directory name.
func ValidateID(id string) error {
	if id == "" {
		return fmt.Errorf("plugin id cannot be empty")
	}
	if id == "." || id == ".." {
		return fmt.Errorf("invalid plugin id %q", id)
	}
	if len(id) > 128 {
		return fmt.Errorf("plugin id %q exceeds 128 characters", id)
	}
	if !idPattern.MatchString(id) {
		return fmt.Errorf("invalid plugin id %q (must match ^[a-zA-Z0-9][a-zA-Z0-9._-]*$)", id)
	}
	return nil
}

// SanitizeID derives a valid lowercase plugin directory ID from a repository or manifest name.
func SanitizeID(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, ".git")
	s = strings.ToLower(s)
	s = invalidIDChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, ".-_")
	if s == "" || s == "." || s == ".." {
		return "plugin"
	}
	if len(s) > 128 {
		s = strings.Trim(s[:128], ".-_")
		if s == "" {
			return "plugin"
		}
	}
	return s
}
