// flatmaint keeps Flatpak installations updated and tidy.
//
// It is meant to be run from a weekly systemd timer as root: it updates the
// system installation, then every human user's per-user installation (via
// runuser), and finally removes unused runtimes. It can also be run by a
// normal user to update just their own installation.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

var version = "dev"

const (
	discoverUnit      = "app-org.kde.discover.notifier@autostart.service"
	discoverAutostart = "org.kde.discover.notifier.desktop"
)

type options struct {
	scope    string
	clean    bool
	dryRun   bool
	verbose  bool
	onlyUser string
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("flatmaint: ")

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "update":
		err = cmdUpdate(os.Args[2:])
	case "status":
		err = cmdStatus(os.Args[2:])
	case "mask-discover":
		err = cmdDiscover(true)
	case "unmask-discover":
		err = cmdDiscover(false)
	case "version", "--version", "-v":
		fmt.Println(version)
	case "help", "--help", "-h":
		usage()
	default:
		err = fmt.Errorf("unknown command %q (try --help)", os.Args[1])
	}
	if err != nil {
		log.Fatal(err)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `flatmaint %s - Flatpak maintenance

Usage:
  flatmaint update [--scope all|system|user] [--only-user NAME]
                   [--no-clean] [--dry-run] [--verbose]
  flatmaint status
  flatmaint mask-discover
  flatmaint unmask-discover
  flatmaint version

"update" refreshes Flatpak installations and removes unused runtimes.
Run it as root to cover the system installation and all human users,
or as a normal user to cover only your own installation.
`, version)
}

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	scope := fs.String("scope", "all", "all, system, or user")
	clean := fs.Bool("clean", true, "remove unused runtimes after updating")
	dryRun := fs.Bool("dry-run", false, "only report what would be done")
	verbose := fs.Bool("verbose", false, "log flatpak output")
	onlyUser := fs.String("only-user", "", "limit user-scope updates to this user (root only)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *scope != "all" && *scope != "system" && *scope != "user" {
		return fmt.Errorf("invalid --scope %q", *scope)
	}
	if _, err := exec.LookPath("flatpak"); err != nil {
		return errors.New("flatpak is not installed")
	}
	return runUpdate(options{
		scope:    *scope,
		clean:    *clean,
		dryRun:   *dryRun,
		verbose:  *verbose,
		onlyUser: *onlyUser,
	})
}

func runUpdate(opts options) error {
	root := os.Geteuid() == 0
	failed := false

	doSystem := opts.scope == "system" || opts.scope == "all"
	doUser := opts.scope == "user" || opts.scope == "all"

	if doSystem && !root {
		if opts.scope == "system" {
			return errors.New("--scope system requires root")
		}
		log.Print("not root: skipping the system installation")
		doSystem = false
	}

	if doSystem {
		if err := maintain("system", opts, runFlatpak); err != nil {
			log.Printf("system: %v", err)
			failed = true
		}
	}

	if doUser {
		if !root {
			if opts.onlyUser != "" {
				log.Print("--only-user is ignored without root")
			}
			if err := maintain("user", opts, runFlatpak); err != nil {
				log.Printf("user: %v", err)
				failed = true
			}
		} else {
			users, err := targetUsers(opts.onlyUser)
			if err != nil {
				log.Printf("users: %v", err)
				failed = true
			}
			if len(users) == 0 && err == nil {
				log.Print("user: no users with a Flatpak installation found")
			}
			for _, u := range users {
				run := func(args []string) ([]byte, error) {
					return runAsUser(u, args)
				}
				if err := maintainUser(u, opts, run); err != nil {
					log.Printf("%s: %v", u.name, err)
					failed = true
				}
			}
		}
	}

	if failed {
		return errors.New("one or more Flatpak installations failed")
	}
	return nil
}

func maintain(scope string, opts options, run func([]string) ([]byte, error)) error {
	return maintainScope(scope, scope, opts, run)
}

func maintainUser(u account, opts options, run func([]string) ([]byte, error)) error {
	return maintainScope(u.name, "user", opts, run)
}

func maintainScope(label, scope string, opts options, run func([]string) ([]byte, error)) error {
	if opts.dryRun {
		out, err := run(flatpakUpdateArgs(scope, true))
		if err != nil {
			return fmt.Errorf("check: %v: %s", err, oneLine(out))
		}
		log.Printf("%s: %s", label, summarize(out))
		if opts.clean {
			log.Printf("%s: would remove unused runtimes", label)
		}
		return nil
	}

	out, err := run(flatpakUpdateArgs(scope, false))
	if err != nil {
		return fmt.Errorf("update: %v: %s", err, oneLine(out))
	}
	if opts.verbose {
		log.Printf("%s update output:\n%s", label, strings.TrimSpace(string(out)))
	}
	log.Printf("%s: %s", label, summarize(out))

	if opts.clean {
		out, err = run(flatpakCleanArgs(scope))
		if err != nil {
			return fmt.Errorf("clean: %v: %s", err, oneLine(out))
		}
		if opts.verbose {
			log.Printf("%s clean output:\n%s", label, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func flatpakUpdateArgs(scope string, dryRun bool) []string {
	if dryRun {
		return []string{"update", "--" + scope, "--no-deploy"}
	}
	return []string{"update", "--" + scope, "--noninteractive"}
}

func flatpakCleanArgs(scope string) []string {
	return []string{"uninstall", "--unused", "--" + scope, "--noninteractive"}
}

func runFlatpak(args []string) ([]byte, error) {
	return exec.Command("flatpak", args...).CombinedOutput()
}

func runAsUser(u account, args []string) ([]byte, error) {
	env := []string{
		"HOME=" + u.home,
		"USER=" + u.name,
		"LOGNAME=" + u.name,
	}
	if dir := "/run/user/" + u.uid; dirExists(dir) {
		env = append(env, "XDG_RUNTIME_DIR="+dir)
	}
	cmdArgs := []string{"-u", u.name, "--", "env"}
	cmdArgs = append(cmdArgs, env...)
	cmdArgs = append(cmdArgs, "flatpak")
	cmdArgs = append(cmdArgs, args...)
	return exec.Command("runuser", cmdArgs...).CombinedOutput()
}

func summarize(out []byte) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return "done"
	}
	if strings.Contains(s, "Nothing to update") {
		return "nothing to update"
	}
	return oneLine(out)
}

func oneLine(out []byte) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return "no output"
	}
	return strings.Join(strings.Split(s, "\n"), "; ")
}

// --- status ---------------------------------------------------------------

type ref struct {
	app     string
	branch  string
	install string
	origin  string
	version string
}

func cmdStatus(args []string) error {
	if len(args) > 0 {
		return errors.New("status takes no arguments")
	}
	if _, err := exec.LookPath("flatpak"); err != nil {
		return errors.New("flatpak is not installed")
	}
	apps, err := flatpakList("--app")
	if err != nil {
		return err
	}
	runtimes, err := flatpakList("--runtime")
	if err != nil {
		return err
	}
	printRefs("Applications", apps)
	printRefs("Runtimes", runtimes)
	printDuplicates("Applications", apps)
	printDuplicates("Runtimes", runtimes)
	return nil
}

func flatpakList(kind string) ([]ref, error) {
	args := []string{"list", kind, "--columns=application,branch,installation,origin,version"}
	out, err := exec.Command("flatpak", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("flatpak list: %w", err)
	}
	var refs []ref
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\t")
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		for len(f) < 5 {
			f = append(f, "")
		}
		refs = append(refs, ref{app: f[0], branch: f[1], install: f[2], origin: f[3], version: f[4]})
	}
	return refs, sc.Err()
}

func printRefs(title string, refs []ref) {
	fmt.Printf("\n%s\n", title)
	for _, r := range refs {
		extra := r.version
		if extra == "" {
			extra = "-"
		}
		fmt.Printf("  %-8s %-45s %-10s %-12s %s\n", r.install, r.app, r.branch, extra, r.origin)
	}
	if len(refs) == 0 {
		fmt.Println("  (none)")
	}
}

func printDuplicates(title string, refs []ref) {
	// Key by app and branch: the same runtime on different branches (e.g.
	// freedesktop 25.08 vs 26.08) is not a duplicate.
	key := func(r ref) string { return r.app + "/" + r.branch }
	byRef := make(map[string]map[string]bool)
	labels := make(map[string]string)
	for _, r := range refs {
		k := key(r)
		if byRef[k] == nil {
			byRef[k] = make(map[string]bool)
		}
		byRef[k][r.install] = true
		labels[k] = r.app + "/" + r.branch
	}
	var dups []string
	for k, installs := range byRef {
		if len(installs) > 1 {
			var names []string
			for i := range installs {
				names = append(names, i)
			}
			sort.Strings(names)
			dups = append(dups, fmt.Sprintf("%s (%s)", labels[k], strings.Join(names, ", ")))
		}
	}
	if len(dups) == 0 {
		return
	}
	sort.Strings(dups)
	fmt.Printf("\nDuplicated %s across installations\n", title)
	for _, d := range dups {
		fmt.Printf("  %s\n", d)
	}
}

// --- Discover notifier ----------------------------------------------------

func cmdDiscover(mask bool) error {
	if os.Geteuid() == 0 {
		return errors.New("run this as your desktop user, not root")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".config", "autostart", discoverAutostart)

	if mask {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		desktop := "[Desktop Entry]\nType=Application\nName=Discover\nHidden=true\n"
		if err := os.WriteFile(path, []byte(desktop), 0o644); err != nil {
			return err
		}
		if out, err := exec.Command("systemctl", "--user", "mask", "--now", discoverUnit).CombinedOutput(); err != nil {
			log.Printf("warning: systemctl --user mask failed: %v: %s", err, oneLine(out))
		}
		log.Print("Discover update notifier disabled")
		return nil
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if out, err := exec.Command("systemctl", "--user", "unmask", discoverUnit).CombinedOutput(); err != nil {
		log.Printf("warning: systemctl --user unmask failed: %v: %s", err, oneLine(out))
	}
	log.Print("Discover update notifier restored")
	return nil
}

// --- users ----------------------------------------------------------------

type account struct {
	name   string
	uid    string
	uidNum int
	home   string
	shell  string
}

func targetUsers(only string) ([]account, error) {
	if only != "" {
		u, err := user.Lookup(only)
		if err != nil {
			return nil, err
		}
		n, _ := strconv.Atoi(u.Uid)
		return []account{{name: u.Username, uid: u.Uid, uidNum: n, home: u.HomeDir}}, nil
	}

	f, err := os.Open("/etc/passwd")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []account
	for _, a := range parsePasswd(f) {
		if a.uidNum < 1000 || a.uidNum >= 65534 {
			continue
		}
		if isNoLogin(a.shell) {
			continue
		}
		if !dirExists(filepath.Join(a.home, ".local", "share", "flatpak")) {
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func parsePasswd(r io.Reader) []account {
	var out []account
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ":")
		if len(f) < 7 {
			continue
		}
		n, err := strconv.Atoi(f[2])
		if err != nil {
			continue
		}
		out = append(out, account{name: f[0], uid: f[2], uidNum: n, home: f[5], shell: f[6]})
	}
	return out
}

func isNoLogin(shell string) bool {
	switch shell {
	case "/usr/bin/nologin", "/sbin/nologin", "/bin/false", "/usr/bin/false":
		return true
	}
	return strings.HasSuffix(shell, "/nologin")
}

func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}
