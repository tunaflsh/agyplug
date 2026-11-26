package gitutil

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// CommitInfo represents a single commit entry from git log.
type CommitInfo struct {
	Hash    string `json:"hash"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
}

// Run executes a git subcommand with deterministic formatting and color disabled.
func Run(dir string, args ...string) (string, error) {
	fullArgs := make([]string, 0, len(args)+3)
	fullArgs = append(fullArgs, "-c", "color.ui=never", "--no-pager")
	fullArgs = append(fullArgs, args...)

	cmd := exec.Command("git", fullArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return stdout.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return stdout.String(), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return stdout.String(), nil
}

// Clone clones a git repository into dest, optionally checking out ref (branch, tag, or commit SHA).
func Clone(url, dest, ref string) error {
	if ref != "" {
		if _, err := Run("", "clone", "--branch", ref, "--", url, dest); err == nil {
			return nil
		}
		// Ref may be a raw commit SHA rather than a branch/tag; clean partial dest and fall back to full clone + detached checkout.
		_ = os.RemoveAll(dest)
	}
	if _, err := Run("", "clone", "--", url, dest); err != nil {
		_ = os.RemoveAll(dest)
		return err
	}
	if ref != "" {
		if _, err := Run(dest, "checkout", "--detach", ref); err != nil {
			_ = os.RemoveAll(dest)
			return err
		}
	}
	return nil
}

// HeadCommit returns the full SHA of HEAD in repoDir.
func HeadCommit(repoDir string) (string, error) {
	out, err := Run(repoDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ShortCommit returns an abbreviated commit hash for display.
func ShortCommit(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// IsDirty reports whether the git working tree in repoDir has uncommitted changes.
func IsDirty(repoDir string) (bool, error) {
	out, err := Run(repoDir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// Fetch fetches branches and tags from origin, pruning deleted remote refs.
func Fetch(repoDir string) error {
	_, err := Run(repoDir, "fetch", "--tags", "--prune", "origin")
	return err
}

// ResolveTarget determines the target ref, target commit SHA, and whether the target is a branch.
func ResolveTarget(repoDir, ref string) (targetRef string, targetSHA string, isBranch bool, err error) {
	if ref == "" {
		if out, symErr := Run(repoDir, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); symErr == nil {
			branch := strings.TrimPrefix(strings.TrimSpace(out), "refs/remotes/origin/")
			if branch != "" {
				if sha, revErr := verifyCommit(repoDir, "refs/remotes/origin/"+branch); revErr == nil {
					return branch, sha, true, nil
				}
			}
		}
		if out, upErr := Run(repoDir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); upErr == nil {
			up := strings.TrimSpace(out)
			branch := strings.TrimPrefix(up, "origin/")
			if sha, revErr := verifyCommit(repoDir, up); revErr == nil {
				return branch, sha, true, nil
			}
		}
		for _, candidate := range []string{"main", "master"} {
			if sha, revErr := verifyCommit(repoDir, "refs/remotes/origin/"+candidate); revErr == nil {
				return candidate, sha, true, nil
			}
		}
		sha, headErr := HeadCommit(repoDir)
		if headErr != nil {
			return "", "", false, fmt.Errorf("cannot determine remote default branch or HEAD: %w", headErr)
		}
		return "HEAD", sha, false, nil
	}

	if sha, revErr := verifyCommit(repoDir, "refs/remotes/origin/"+ref); revErr == nil {
		return ref, sha, true, nil
	}
	if sha, revErr := verifyCommit(repoDir, "refs/tags/"+ref); revErr == nil {
		return ref, sha, false, nil
	}
	if sha, revErr := verifyCommit(repoDir, ref); revErr == nil {
		return ref, sha, false, nil
	}
	return "", "", false, fmt.Errorf("ref %q not found in %s", ref, repoDir)
}

func verifyCommit(repoDir, spec string) (string, error) {
	out, err := Run(repoDir, "rev-parse", "--verify", spec+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// UpdateTo advances or checks out repoDir to targetSHA according to branch/detached semantics.
func UpdateTo(repoDir, targetRef, targetSHA string, isBranch, force bool) error {
	if isBranch {
		if force {
			_, err := Run(repoDir, "checkout", "-B", targetRef, targetSHA)
			return err
		}
		curBranchOut, err := Run(repoDir, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return err
		}
		curBranch := strings.TrimSpace(curBranchOut)
		if curBranch != targetRef {
			if _, refErr := Run(repoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+targetRef); refErr == nil {
				if _, err := Run(repoDir, "checkout", targetRef); err != nil {
					return err
				}
			} else {
				_, err := Run(repoDir, "checkout", "-b", targetRef, targetSHA)
				return err
			}
		}
		_, err = Run(repoDir, "merge", "--ff-only", targetSHA)
		return err
	}

	args := []string{"checkout"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--detach", targetSHA)
	_, err := Run(repoDir, args...)
	return err
}

// CommitsBetween returns up to limit commit summaries and the total commit count in oldSHA..newSHA.
func CommitsBetween(repoDir, oldSHA, newSHA string, limit int) ([]CommitInfo, int, error) {
	if oldSHA == "" || newSHA == "" || oldSHA == newSHA {
		return nil, 0, nil
	}
	rangeSpec := oldSHA + ".." + newSHA
	countOut, err := Run(repoDir, "rev-list", "--count", rangeSpec)
	if err != nil {
		return nil, 0, err
	}
	total, err := strconv.Atoi(strings.TrimSpace(countOut))
	if err != nil {
		return nil, 0, fmt.Errorf("parse commit count %q: %w", countOut, err)
	}
	if total == 0 {
		return nil, 0, nil
	}

	args := []string{"log", "--format=%H%x00%h%x00%s"}
	if limit > 0 {
		args = append(args, "-n", strconv.Itoa(limit))
	}
	args = append(args, rangeSpec)

	logOut, err := Run(repoDir, args...)
	if err != nil {
		return nil, 0, err
	}
	var commits []CommitInfo
	for _, line := range strings.Split(strings.TrimRight(logOut, "\r\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x00", 3)
		if len(parts) != 3 {
			continue
		}
		commits = append(commits, CommitInfo{
			Hash:    parts[0],
			Short:   parts[1],
			Subject: parts[2],
		})
	}
	return commits, total, nil
}

// TopLevel returns the git repository root for dir, or an error if dir is not inside a git work tree.
func TopLevel(dir string) (string, error) {
	out, err := Run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return filepath.Clean(strings.TrimSpace(out)), nil
}

// ExcludeFile resolves the path to git's info/exclude file for dir, supporting normal repos and worktrees.
func ExcludeFile(dir string) (string, error) {
	out, err := Run(dir, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err == nil {
		p := strings.TrimSpace(out)
		if p != "" {
			return filepath.Clean(p), nil
		}
	}
	out, err = Run(dir, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return "", err
	}
	p := strings.TrimSpace(out)
	if p == "" {
		return "", errors.New("empty git info/exclude path")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return filepath.Clean(p), nil
}
