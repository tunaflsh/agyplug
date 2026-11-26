package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/tunaflsh/agyplug/internal/config"
	"github.com/tunaflsh/agyplug/internal/gitutil"
	"github.com/tunaflsh/agyplug/internal/manager"
	"github.com/tunaflsh/agyplug/internal/source"
)

var errHelpRequested = errors.New("help requested")

// Run executes the agyplug CLI and returns the process exit code.
func Run(args []string, version string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printRootHelp(stdout)
		return 0
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "-h", "--help", "help":
		if len(rest) > 0 {
			return printSubcommandHelp(rest[0], stdout, stderr)
		}
		printRootHelp(stdout)
		return 0
	case "-v", "--version", "version":
		fmt.Fprintf(stdout, "agyplug %s\n", version)
		return 0
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	mgr := manager.New(paths)

	var runErr error
	switch cmd {
	case "add", "install":
		runErr = runAdd(mgr, rest, stdout)
	case "attach", "link", "use":
		runErr = runAttach(mgr, rest, stdout)
	case "detach", "unlink":
		runErr = runDetach(mgr, rest, stdout)
	case "update", "up":
		runErr = runUpdate(mgr, rest, stdout)
	case "sync":
		runErr = runSync(mgr, rest, stdout)
	case "list", "ls":
		runErr = runList(mgr, rest, stdout)
	case "status", "info":
		runErr = runStatus(mgr, rest, stdout)
	case "remove", "rm", "uninstall":
		runErr = runRemove(mgr, rest, stdout)
	case "validate":
		runErr = runValidate(mgr, rest, stdout)
	case "doctor":
		runErr = runDoctor(mgr, rest, stdout)
	default:
		fmt.Fprintf(stderr, "error: unknown command %q\n\n", cmd)
		printRootHelp(stderr)
		return 2
	}

	if errors.Is(runErr, errHelpRequested) {
		return 0
	}
	if runErr != nil {
		fmt.Fprintf(stderr, "error: %v\n", runErr)
		return 1
	}
	return 0
}

func runAdd(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.AddOptions
	var attachWS, help, jsonOut bool

	fp := newFlagParser()
	fp.String(&opts.ID, "--id", "--name", "-n", "--as")
	fp.String(&opts.Ref, "--ref")
	fp.String(&opts.Subdir, "--subdir")
	fp.Bool(&opts.AttachGlobal, "--global", "-g")
	fp.Bool(&attachWS, "--attach", "-a")
	fp.String(&opts.Workspace, "--workspace", "-w")
	fp.Bool(&opts.UseCWD, "--cwd")
	fp.Bool(&opts.NoExclude, "--no-exclude")
	fp.Bool(&opts.Force, "--force", "-f")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printAddHelp(stdout)
		return errHelpRequested
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: agyplug add <source> [flags]")
	}
	opts.Source = pos[0]
	opts.AttachWS = attachWS || opts.Workspace != "" || opts.UseCWD

	res, err := mgr.Add(opts)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(stdout, res)
	}

	commitInfo := ""
	if res.Record.Commit != "" {
		commitInfo = " @" + gitutil.ShortCommit(res.Record.Commit)
	}
	verInfo := ""
	if res.Record.Version != "" {
		verInfo = " (v" + res.Record.Version + ")"
	}
	fmt.Fprintf(stdout, "Added %s%s%s\n", res.Record.ID, verInfo, commitInfo)
	if res.Record.SourceType == source.TypeGit {
		fmt.Fprintf(stdout, "  source: %s\n", res.Record.URL)
		fmt.Fprintf(stdout, "  store:  %s\n", filepath.Join(mgr.Paths.StoreDir, res.Record.ID))
	} else {
		fmt.Fprintf(stdout, "  source: %s (local)\n", res.Record.LocalPath)
	}
	if res.Record.Subdir != "" {
		fmt.Fprintf(stdout, "  subdir: %s\n", res.Record.Subdir)
	}
	for _, a := range res.Attachments {
		printAttachmentLine(stdout, a)
	}
	return nil
}

func runAttach(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.AttachOptions
	var help, jsonOut bool

	fp := newFlagParser()
	fp.Bool(&opts.Global, "--global", "-g")
	fp.String(&opts.Workspace, "--workspace", "-w")
	fp.Bool(&opts.UseCWD, "--cwd")
	fp.Bool(&opts.NoExclude, "--no-exclude")
	fp.Bool(&opts.Force, "--force", "-f")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printAttachHelp(stdout)
		return errHelpRequested
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: agyplug attach <id> [--global | --workspace <dir>] [flags]")
	}
	opts.PluginID = pos[0]

	res, err := mgr.Attach(opts)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "Attached %s -> %s", res.PluginID, res.TargetPath)
	if res.GitExcluded {
		fmt.Fprint(stdout, " (excluded in git info/exclude)")
	}
	fmt.Fprintln(stdout)
	for _, w := range res.Warnings {
		fmt.Fprintf(stdout, "  warning: %s\n", w)
	}
	return nil
}

func runDetach(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.DetachOptions
	var help, jsonOut bool

	fp := newFlagParser()
	fp.Bool(&opts.Global, "--global", "-g")
	fp.String(&opts.Workspace, "--workspace", "-w")
	fp.Bool(&opts.UseCWD, "--cwd")
	fp.Bool(&opts.All, "--all")
	fp.Bool(&opts.Force, "--force", "-f")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printDetachHelp(stdout)
		return errHelpRequested
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: agyplug detach <id> [--global | --workspace <dir> | --all] [flags]")
	}
	opts.PluginID = pos[0]

	res, err := mgr.Detach(opts)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(stdout, res)
	}
	for _, p := range res.Removed {
		fmt.Fprintf(stdout, "Detached %s from %s\n", res.PluginID, p)
	}
	return nil
}

func runUpdate(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.UpdateOptions
	var all, help, jsonOut bool

	fp := newFlagParser()
	fp.Bool(&opts.CheckOnly, "--check", "--dry-run")
	fp.Bool(&opts.NoSync, "--no-sync")
	fp.Bool(&all, "--all")
	fp.Bool(&opts.Force, "--force", "-f")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printUpdateHelp(stdout)
		return errHelpRequested
	}
	opts.PluginIDs = pos

	results, err := mgr.Update(opts)
	if err != nil {
		return err
	}
	if jsonOut {
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
		return updateFailureErr(results, opts.CheckOnly)
	}

	if len(results) == 0 {
		fmt.Fprintln(stdout, "No plugins in store.")
		return nil
	}

	for _, r := range results {
		switch {
		case r.Error != "":
			fmt.Fprintf(stdout, "%s: error: %s\n", r.PluginID, r.Error)
		case opts.CheckOnly:
			if r.UpdateAvailable {
				fmt.Fprintf(stdout, "%s: update available %s -> %s (%d commit(s))\n",
					r.PluginID, gitutil.ShortCommit(r.OldCommit), gitutil.ShortCommit(r.NewCommit), r.TotalCommits)
				for _, c := range r.Commits {
					fmt.Fprintf(stdout, "  %s %s\n", c.Short, c.Subject)
				}
			} else if r.SourceType == source.TypeLocal {
				fmt.Fprintf(stdout, "%s: local source\n", r.PluginID)
			} else {
				fmt.Fprintf(stdout, "%s: up to date (%s)\n", r.PluginID, gitutil.ShortCommit(r.OldCommit))
			}
		case r.Updated:
			fmt.Fprintf(stdout, "%s: updated %s -> %s (%d commit(s))\n",
				r.PluginID, gitutil.ShortCommit(r.OldCommit), gitutil.ShortCommit(r.NewCommit), r.TotalCommits)
			for _, c := range r.Commits {
				fmt.Fprintf(stdout, "  %s %s\n", c.Short, c.Subject)
			}
		case r.SourceType == source.TypeLocal:
			fmt.Fprintf(stdout, "%s: local source refreshed\n", r.PluginID)
		default:
			fmt.Fprintf(stdout, "%s: up to date (%s)\n", r.PluginID, gitutil.ShortCommit(r.NewCommit))
		}

		for _, s := range r.SyncResults {
			label := s.TargetPath
			if s.Error != "" {
				fmt.Fprintf(stdout, "  [%s] %s: %s\n", s.Status, label, s.Error)
			} else {
				fmt.Fprintf(stdout, "  [%s] %s\n", s.Status, label)
			}
		}
	}
	return updateFailureErr(results, opts.CheckOnly)
}

func updateFailureErr(results []manager.UpdateResult, checkOnly bool) error {
	var failed int
	for _, r := range results {
		if r.Error != "" {
			failed++
			continue
		}
		if checkOnly {
			continue
		}
		for _, s := range r.SyncResults {
			if s.Status == "error" || s.Status == "modified" {
				failed++
			}
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d update/sync issue(s) occurred", failed)
	}
	return nil
}

func runSync(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.SyncOptions
	var all, help, jsonOut bool

	fp := newFlagParser()
	fp.Bool(&opts.Global, "--global", "-g")
	fp.String(&opts.Workspace, "--workspace", "-w")
	fp.Bool(&opts.UseCWD, "--cwd")
	fp.Bool(&all, "--all")
	fp.Bool(&opts.Force, "--force", "-f")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printSyncHelp(stdout)
		return errHelpRequested
	}
	opts.PluginIDs = pos

	results, err := mgr.Sync(opts)
	if err != nil {
		return err
	}
	if jsonOut {
		if err := writeJSON(stdout, results); err != nil {
			return err
		}
	} else if len(results) == 0 {
		fmt.Fprintln(stdout, "No matching attachments to sync.")
	} else {
		for _, r := range results {
			if r.Error != "" {
				fmt.Fprintf(stdout, "%s [%s] %s: %s\n", r.PluginID, r.Status, r.TargetPath, r.Error)
			} else {
				fmt.Fprintf(stdout, "%s [%s] %s\n", r.PluginID, r.Status, r.TargetPath)
			}
		}
	}

	var failed int
	for _, r := range results {
		if r.Status == "error" || r.Status == "modified" {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d attachment sync(s) failed", failed)
	}
	return nil
}

func runList(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.ListOptions
	var globalOnly, help, jsonOut bool

	fp := newFlagParser()
	fp.Bool(&globalOnly, "--global", "-g")
	fp.String(&opts.Workspace, "--workspace", "-w")
	fp.Bool(&opts.UseCWD, "--cwd")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printListHelp(stdout)
		return errHelpRequested
	}
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument(s): %s", strings.Join(pos, " "))
	}

	entries, err := mgr.List(opts)
	if err != nil {
		return err
	}
	if globalOnly {
		filtered := entries[:0]
		for _, e := range entries {
			if e.AttachedGlobal {
				filtered = append(filtered, e)
			}
		}
		entries = filtered
	}
	if jsonOut {
		return writeJSON(stdout, entries)
	}
	if len(entries) == 0 {
		fmt.Fprintln(stdout, "No plugins in store. Add one with `agyplug add <source>`.")
		return nil
	}

	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tVERSION\tTYPE\tREV\tATTACHMENTS\tSOURCE")
	for _, e := range entries {
		ver := e.Version
		if ver == "" {
			ver = "-"
		}
		rev := "-"
		if e.Commit != "" {
			rev = gitutil.ShortCommit(e.Commit)
		}
		att := fmt.Sprintf("%d", e.AttachmentCount)
		var tags []string
		if e.AttachedGlobal {
			tags = append(tags, "global")
		}
		if e.AttachedCurrent {
			tags = append(tags, "cwd")
		}
		if len(tags) > 0 {
			att = fmt.Sprintf("%d (%s)", e.AttachmentCount, strings.Join(tags, ","))
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", e.ID, ver, e.SourceType, rev, att, e.Source)
	}
	return tw.Flush()
}

func runStatus(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.StatusOptions
	var help, jsonOut bool

	fp := newFlagParser()
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printStatusHelp(stdout)
		return errHelpRequested
	}
	opts.PluginIDs = pos

	entries, err := mgr.Status(opts)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(stdout, entries)
	}
	if len(entries) == 0 {
		fmt.Fprintln(stdout, "No plugins in store.")
		return nil
	}

	for i, e := range entries {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		rec := e.Record
		fmt.Fprintf(stdout, "%s", rec.ID)
		if rec.Version != "" {
			fmt.Fprintf(stdout, " (v%s)", rec.Version)
		}
		if e.DirtyStore {
			fmt.Fprint(stdout, " [dirty store]")
		}
		fmt.Fprintln(stdout)
		if rec.SourceType == source.TypeGit {
			fmt.Fprintf(stdout, "  source: %s", rec.URL)
			if rec.Ref != "" {
				fmt.Fprintf(stdout, " @%s", rec.Ref)
			}
			if rec.Commit != "" {
				fmt.Fprintf(stdout, " (%s)", gitutil.ShortCommit(rec.Commit))
			}
			fmt.Fprintln(stdout)
		} else {
			fmt.Fprintf(stdout, "  source: %s (local)\n", rec.LocalPath)
		}
		if rec.Subdir != "" {
			fmt.Fprintf(stdout, "  subdir: %s\n", rec.Subdir)
		}
		fmt.Fprintf(stdout, "  components: skills=%d agents=%d rules=%d mcp=%v hooks=%v\n",
			len(e.Components.Skills), len(e.Components.Agents), len(e.Components.Rules), e.Components.HasMCP, e.Components.HasHooks)
		if len(e.Attachments) == 0 {
			fmt.Fprintln(stdout, "  attachments: none")
			continue
		}
		fmt.Fprintln(stdout, "  attachments:")
		for _, a := range e.Attachments {
			extra := ""
			if a.GitExcluded {
				extra = ", git-excluded"
			}
			fmt.Fprintf(stdout, "    - [%s%s] %s\n", a.State, extra, a.TargetPath)
		}
	}
	return nil
}

func runRemove(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.RemoveOptions
	var help, jsonOut bool

	fp := newFlagParser()
	fp.Bool(&opts.Force, "--force", "-f")
	fp.Bool(&opts.KeepTargets, "--keep-targets")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printRemoveHelp(stdout)
		return errHelpRequested
	}
	if len(pos) != 1 {
		return fmt.Errorf("usage: agyplug remove <id> [--force] [--keep-targets]")
	}
	opts.PluginID = pos[0]

	res, err := mgr.Remove(opts)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(stdout, res)
	}
	for _, p := range res.DetachedTargets {
		fmt.Fprintf(stdout, "Detached %s\n", p)
	}
	fmt.Fprintf(stdout, "Removed %s from store\n", res.PluginID)
	return nil
}

func runValidate(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var strict, help, jsonOut bool

	fp := newFlagParser()
	fp.Bool(&strict, "--strict")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printValidateHelp(stdout)
		return errHelpRequested
	}
	if len(pos) > 1 {
		return fmt.Errorf("usage: agyplug validate [<id|path>] [--strict] [--json]")
	}
	target := "."
	if len(pos) == 1 {
		target = pos[0]
	}

	res, err := mgr.Validate(target, strict)
	if err != nil {
		return err
	}
	if jsonOut {
		if err := writeJSON(stdout, res); err != nil {
			return err
		}
	} else {
		status := "valid"
		if !res.Valid {
			status = "invalid"
		}
		fmt.Fprintf(stdout, "%s: %s (agy=%v)\n", res.Dir, status, res.AgyUsed)
		for _, f := range res.Findings {
			fmt.Fprintf(stdout, "  [%s] %s: %s\n", f.Severity, f.File, f.Message)
		}
	}
	if !res.Valid {
		return fmt.Errorf("validation failed for %s", res.Dir)
	}
	return nil
}

func runDoctor(mgr *manager.Manager, args []string, stdout io.Writer) error {
	var opts manager.DoctorOptions
	var help, jsonOut bool

	fp := newFlagParser()
	fp.String(&opts.Workspace, "--workspace", "-w")
	fp.Bool(&opts.UseCWD, "--cwd")
	fp.Bool(&opts.Prune, "--prune")
	fp.Bool(&jsonOut, "--json")
	fp.Bool(&help, "--help", "-h")

	pos, err := fp.Parse(args)
	if err != nil {
		return err
	}
	if help {
		printDoctorHelp(stdout)
		return errHelpRequested
	}
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument(s): %s", strings.Join(pos, " "))
	}

	res, err := mgr.Doctor(opts)
	if err != nil {
		return err
	}
	if jsonOut {
		if err := writeJSON(stdout, res); err != nil {
			return err
		}
	} else {
		for _, p := range res.Pruned {
			fmt.Fprintf(stdout, "Pruned stale attachment: %s\n", p)
		}
		if res.Healthy {
			fmt.Fprintln(stdout, "Healthy: no issues found.")
		} else {
			for _, iss := range res.Issues {
				fmt.Fprintf(stdout, "[%s] (%s) %s: %s\n", iss.Severity, iss.Kind, iss.Path, iss.Message)
			}
		}
	}
	if !res.Healthy {
		return fmt.Errorf("%d issue(s) found", len(res.Issues))
	}
	return nil
}

func printAttachmentLine(stdout io.Writer, a manager.AttachResult) {
	extra := ""
	if a.GitExcluded {
		extra = " (git-excluded)"
	}
	fmt.Fprintf(stdout, "  attached (%s): %s%s\n", a.Scope, a.TargetPath, extra)
	for _, w := range a.Warnings {
		fmt.Fprintf(stdout, "  warning: %s\n", w)
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func printRootHelp(w io.Writer) {
	fmt.Fprint(w, `agyplug - Plugin manager for Google Antigravity (Git repos and local folders)

Usage:
  agyplug <command> [arguments] [flags]

Commands:
  add        Clone a git repo or register a local dir in the central store
  attach     Copy a stored plugin globally or into a workspace
  detach     Remove an attached plugin from global or workspace scope
  update     Fetch upstream updates and re-sync all attached targets
  sync       Re-sync attached targets from store without fetching remotes
  list       List plugins in the store
  status     Show detailed status of stored plugins and attachments
  remove     Delete a plugin from the store
  validate   Run built-in and 'agy plugin validate' checks
  doctor     Check store, attached copies, and duplicate plugin names
  version    Print version
  help       Show help for a command

Run 'agyplug <command> --help' for command-specific flags.
`)
}

func printSubcommandHelp(cmd string, stdout, stderr io.Writer) int {
	switch cmd {
	case "add", "install":
		printAddHelp(stdout)
	case "attach", "link", "use":
		printAttachHelp(stdout)
	case "detach", "unlink":
		printDetachHelp(stdout)
	case "update", "up":
		printUpdateHelp(stdout)
	case "sync":
		printSyncHelp(stdout)
	case "list", "ls":
		printListHelp(stdout)
	case "status", "info":
		printStatusHelp(stdout)
	case "remove", "rm", "uninstall":
		printRemoveHelp(stdout)
	case "validate":
		printValidateHelp(stdout)
	case "doctor":
		printDoctorHelp(stdout)
	default:
		fmt.Fprintf(stderr, "error: unknown command %q\n", cmd)
		return 2
	}
	return 0
}

func printAddHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug add <source> [flags]

Sources:
  owner/repo[@ref]               GitHub shorthand
  github:owner/repo[@ref]        Explicit GitHub shorthand
  https://github.com/...         Git URL (including /tree/<ref>/<subdir>)
  git@host:owner/repo            SSH git URL
  ./path | /path | ~/path        Local plugin directory (tracked in place)

Flags:
  --id <name>          Override plugin ID / directory name (aliases: --name, -n, --as)
  --ref <ref>          Pin branch, tag, or commit SHA (git sources only)
  --subdir <path>      Subdirectory containing plugin.json (monorepos)
  -g, --global         Also attach to ~/.gemini/config/plugins/<id>
  -a, --attach         Also attach to the current workspace
  -w, --workspace <d>  Target workspace directory (implies --attach)
  --cwd                Use exact cwd instead of git repo root (implies --attach)
  --no-exclude         Do not add workspace target to .git/info/exclude
  -f, --force          Replace existing store entry / overwrite target
  --json               Output JSON
`)
}

func printAttachHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug attach <id> [flags]

Flags:
  -g, --global         Attach to ~/.gemini/config/plugins/<id>
  -w, --workspace <d>  Attach to <d>/.agents/plugins/<id> (default: git root or cwd)
  --cwd                Use exact cwd instead of git repo root
  --no-exclude         Do not add workspace target to .git/info/exclude
  -f, --force          Overwrite unmanaged or locally modified target
  --json               Output JSON
`)
}

func printDetachHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug detach <id> [flags]

Flags:
  -g, --global         Detach from ~/.gemini/config/plugins/<id>
  -w, --workspace <d>  Detach from <d>/.agents/plugins/<id>
  --cwd                Use exact cwd instead of git repo root
  --all                Detach from every global and workspace target
  -f, --force          Remove even if target has local modifications
  --json               Output JSON
`)
}

func printUpdateHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug update [id...] [flags]

Flags:
  --check, --dry-run   Check for upstream updates and local edits without changing files
  --no-sync            Update store only; do not re-sync attached targets
  --all                Update all stored plugins (default when no IDs are given)
  -f, --force          Reset dirty store checkouts and overwrite modified targets
  --json               Output JSON
`)
}

func printSyncHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug sync [id...] [flags]

Flags:
  -g, --global         Sync only global attachments
  -w, --workspace <d>  Sync only attachments in workspace <d>
  --cwd                Use exact cwd instead of git repo root
  --all                Sync all matching attachments (default)
  -f, --force          Overwrite locally modified targets
  --json               Output JSON
`)
}

func printListHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug list [flags]

Flags:
  -g, --global         Show only globally attached plugins
  -w, --workspace <d>  Workspace to highlight as 'cwd'
  --cwd                Use exact cwd instead of git repo root
  --json               Output JSON
`)
}

func printStatusHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug status [id...] [flags]

Flags:
  --json               Output JSON
`)
}

func printRemoveHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug remove <id> [flags]

Flags:
  -f, --force          Detach active targets and remove store entry
  --keep-targets       With --force, leave synced plugin copies on disk
  --json               Output JSON
`)
}

func printValidateHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug validate [<id|path>] [flags]

Flags:
  --strict             Treat warnings as validation failures
  --json               Output JSON
`)
}

func printDoctorHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: agyplug doctor [flags]

Flags:
  -w, --workspace <d>  Workspace directory to inspect
  --cwd                Use exact cwd instead of git repo root
  --prune              Remove stale attachments whose workspace/target no longer exists
  --json               Output JSON
`)
}
