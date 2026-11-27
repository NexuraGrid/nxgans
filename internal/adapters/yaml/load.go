// Package yaml loads the inventory and the desired state from YAML files.
package yaml

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// Host is one inventory entry, with defaults already applied.
type Host struct {
	Name           string            `yaml:"name"`
	Address        string            `yaml:"address"`
	Port           int               `yaml:"port"`
	User           string            `yaml:"user"`
	KeyFile        string            `yaml:"key"`
	KnownHostsFile string            `yaml:"known_hosts"`
	Become         bool              `yaml:"become"`
	Vars           map[string]string `yaml:"vars"`
	Groups         []string          `yaml:"groups"`
	ProxyCommand   string            `yaml:"proxy_command"`
	Jump           string            `yaml:"jump"`
	OS             string            `yaml:"os"` // OSLinux (default) or OSWindows
	// ContainerRuntime runs containers and compose stacks: docker (default), podman or nerdctl.
	ContainerRuntime string `yaml:"container_runtime"`
	// ComposeProvider is the compose tool podman compose runs: auto (default),
	// docker-compose or podman-compose. Empty on hosts that do not use podman.
	ComposeProvider string `yaml:"compose_provider"`
	// PodmanUser runs the host's containers and compose stacks under this
	// user's rootless Podman. Empty is root's Podman (and on non-podman hosts).
	PodmanUser string `yaml:"podman_user"`
	// Hooks fire when an apply of the host ends: the most specific list of
	// the inventory (the host's, else its groups', else the top-level one),
	// with the notifiers it names resolved. Their URLs are not rendered yet
	// (see app.Session.Hooks).
	Hooks []hooks.Hook `yaml:"-"`
	// BecomePassword is set at run time (--ask-become-pass); never read from files.
	BecomePassword string `yaml:"-"`
	// SSHPassword is set at run time (--ask-ssh-pass); never read from files.
	SSHPassword string `yaml:"-"`
}

type hostDefaults struct {
	Port             int               `yaml:"port"`
	User             string            `yaml:"user"`
	KeyFile          string            `yaml:"key"`
	KnownHostsFile   string            `yaml:"known_hosts"`
	Become           *bool             `yaml:"become"`
	Vars             map[string]string `yaml:"vars"`
	ProxyCommand     *string           `yaml:"proxy_command"`
	Jump             *string           `yaml:"jump"`
	OS               string            `yaml:"os"`
	ContainerRuntime string            `yaml:"container_runtime"`
	ComposeProvider  string            `yaml:"compose_provider"`
	PodmanUser       string            `yaml:"podman_user"`
}

type inventoryFile struct {
	Defaults  hostDefaults `yaml:"defaults"`
	Notifiers string       `yaml:"notifiers"` // the notifiers file, relative to the inventory
	Hooks     []hookSpec   `yaml:"hooks"`
	Groups    map[string]struct {
		Vars  map[string]string `yaml:"vars"`
		Hooks *[]hookSpec       `yaml:"hooks"`
	} `yaml:"groups"`
	Hosts []struct {
		Name             string            `yaml:"name"`
		Address          string            `yaml:"address"`
		Port             int               `yaml:"port"`
		User             string            `yaml:"user"`
		KeyFile          string            `yaml:"key"`
		KnownHostsFile   string            `yaml:"known_hosts"`
		Become           *bool             `yaml:"become"`
		Vars             map[string]string `yaml:"vars"`
		VarsFile         string            `yaml:"vars_file"`
		Groups           []string          `yaml:"groups"`
		ProxyCommand     *string           `yaml:"proxy_command"`
		Jump             *string           `yaml:"jump"`
		OS               string            `yaml:"os"`
		ContainerRuntime string            `yaml:"container_runtime"`
		ComposeProvider  string            `yaml:"compose_provider"`
		PodmanUser       string            `yaml:"podman_user"`
		Hooks            *[]hookSpec       `yaml:"hooks"`
	} `yaml:"hosts"`
}

// LoadInventory reads the hosts file. Unknown fields are rejected.
//
// Variables are merged with this precedence (later wins): defaults.vars, the
// vars of each group in the order the host lists them, the host's vars_file
// (relative to the inventory), the host's own vars. A host may only reference groups defined under the top-level groups key.
func LoadInventory(path string) ([]Host, error) {
	var f inventoryFile
	if err := decode(path, &f); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(f.Groups))
	for name := range f.Groups {
		names = append(names, name)
	}
	sort.Strings(names) // report the same error on every run
	for _, name := range names {
		if !groupName.MatchString(name) {
			return nil, fmt.Errorf("%s: invalid group name %q (letters, digits, _ and -)", path, name)
		}
	}
	// Hooks are checked even where no host uses them.
	var notifiers map[string]hooks.Sink
	if f.Notifiers != "" {
		var err error
		if notifiers, err = loadNotifiers(path, f.Notifiers); err != nil {
			return nil, fmt.Errorf("%s: notifiers %s: %w", path, f.Notifiers, err)
		}
	}
	topHooks, err := resolveHooks(f.Hooks, notifiers, f.Notifiers)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	groupHooks := map[string]*[]hooks.Hook{}
	for _, name := range names {
		if specs := f.Groups[name].Hooks; specs != nil {
			hs, err := resolveHooks(*specs, notifiers, f.Notifiers)
			if err != nil {
				return nil, fmt.Errorf("%s: group %s: %w", path, name, err)
			}
			groupHooks[name] = &hs
		}
	}
	d := f.Defaults
	var hosts []Host
	for i, h := range f.Hosts {
		if h.Name == "" || h.Address == "" {
			return nil, fmt.Errorf("%s: host #%d needs name and address", path, i+1)
		}
		hostOS := firstStr(h.OS, d.OS, OSLinux)
		if hostOS != OSLinux && hostOS != OSWindows {
			return nil, fmt.Errorf("%s: host %s: os must be linux or windows, got %q", path, h.Name, hostOS)
		}
		runtime := firstStr(h.ContainerRuntime, d.ContainerRuntime, modules.RuntimeDocker)
		if !modules.ValidRuntime(runtime) {
			return nil, fmt.Errorf("%s: host %s: container_runtime must be docker, podman or nerdctl, got %q", path, h.Name, runtime)
		}
		provider := firstStr(h.ComposeProvider, d.ComposeProvider, modules.ProviderAuto)
		if !modules.ValidComposeProvider(provider) {
			return nil, fmt.Errorf("%s: host %s: compose_provider must be auto, docker-compose or podman-compose, got %q", path, h.Name, provider)
		}
		switch {
		case runtime == modules.RuntimePodman:
		case h.ComposeProvider != "":
			return nil, fmt.Errorf("%s: host %s: compose_provider only applies to container_runtime: podman (this host uses %s)", path, h.Name, runtime)
		default:
			provider = "" // a default for the podman hosts does not apply here
		}
		podmanUser := firstStr(h.PodmanUser, d.PodmanUser, "")
		switch {
		case runtime == modules.RuntimePodman:
		case h.PodmanUser != "":
			return nil, fmt.Errorf("%s: host %s: podman_user only applies to container_runtime: podman (this host uses %s)", path, h.Name, runtime)
		default:
			podmanUser = ""
		}
		if podmanUser != "" && !modules.ValidPodmanUser(podmanUser) {
			return nil, fmt.Errorf("%s: host %s: invalid podman_user %q", path, h.Name, podmanUser)
		}
		if podmanUser == "root" {
			return nil, fmt.Errorf("%s: host %s: podman_user: root is root's Podman, the default (remove podman_user)", path, h.Name)
		}
		defaultUser := "root"
		if hostOS == OSWindows {
			defaultUser = "Administrator"
		}
		out := Host{Name: h.Name, Address: h.Address, Port: first(h.Port, d.Port, 22), OS: hostOS, ContainerRuntime: runtime, ComposeProvider: provider,
			User: firstStr(h.User, d.User, defaultUser), KeyFile: expand(firstStr(h.KeyFile, d.KeyFile, "~/.ssh/id_ed25519")),
			KnownHostsFile: expand(firstStr(h.KnownHostsFile, d.KnownHostsFile, "~/.ssh/known_hosts"))}
		out.Vars = map[string]string{}
		for k, v := range d.Vars {
			out.Vars[k] = v
		}
		seen := map[string]bool{}
		for _, g := range h.Groups {
			group, ok := f.Groups[g]
			if !ok {
				return nil, fmt.Errorf("%s: host %s: group %q is not defined (add it under groups:)", path, h.Name, g)
			}
			if seen[g] {
				return nil, fmt.Errorf("%s: host %s: group %q is listed twice", path, h.Name, g)
			}
			seen[g] = true
			for k, v := range group.Vars {
				out.Vars[k] = v
			}
		}
		if h.VarsFile != "" {
			fileVars, err := readVarsFile(path, h.VarsFile)
			if err != nil {
				return nil, fmt.Errorf("%s: host %s: vars_file %s: %w", path, h.Name, h.VarsFile, err)
			}
			for k, v := range fileVars {
				out.Vars[k] = v
			}
		}
		for k, v := range h.Vars { // host vars override defaults, groups and vars_file
			out.Vars[k] = v
		}
		if err := checkVarPaths(out.Vars); err != nil {
			return nil, fmt.Errorf("%s: host %s: %w", path, h.Name, err)
		}
		out.Groups = append([]string{}, h.Groups...)
		route := [2]*string{d.ProxyCommand, d.Jump}
		if h.ProxyCommand != nil || h.Jump != nil { // a host route replaces the default one
			route = [2]*string{h.ProxyCommand, h.Jump}
		}
		out.ProxyCommand, out.Jump = deref(route[0]), deref(route[1])
		if out.ProxyCommand == "none" {
			out.ProxyCommand = ""
		}
		if out.Jump == "none" {
			out.Jump = ""
		}
		if out.ProxyCommand != "" && out.Jump != "" {
			return nil, fmt.Errorf("%s: host %s: set either proxy_command or jump, not both", path, h.Name)
		}
		switch {
		case h.Become != nil:
			out.Become = *h.Become
		case d.Become != nil:
			out.Become = *d.Become
		}
		if out.Become && hostOS == OSWindows {
			return nil, fmt.Errorf("%s: host %s: become is not supported on windows hosts (connect as an Administrator user instead)", path, h.Name)
		}
		// runuser, which switches to the podman user, needs root.
		if podmanUser != "" && !out.Become && out.User != "root" {
			return nil, fmt.Errorf("%s: host %s: podman_user needs root on the host to run podman as %s (connect as root or set become: true)", path, h.Name, podmanUser)
		}
		out.PodmanUser = podmanUser
		var own *[]hooks.Hook
		if h.Hooks != nil {
			hs, err := resolveHooks(*h.Hooks, notifiers, f.Notifiers)
			if err != nil {
				return nil, fmt.Errorf("%s: host %s: %w", path, h.Name, err)
			}
			own = &hs
		}
		var inGroups []*[]hooks.Hook
		for _, g := range h.Groups {
			inGroups = append(inGroups, groupHooks[g])
		}
		out.Hooks = hostHooks(own, inGroups, topHooks)
		hosts = append(hosts, out)
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("%s: no hosts defined", path)
	}
	return hosts, nil
}

// Operating systems a host can run.
const (
	OSLinux   = "linux"
	OSWindows = "windows"
)

var groupName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type stateFile struct {
	Include  []string `yaml:"include"` // other state files, relative to this one
	Packages []struct {
		Name    string `yaml:"name"`
		State   string `yaml:"state"`
		Version string `yaml:"version"`
		Manager string `yaml:"manager"` // "" or "system" (detected per host), or "flatpak"
		Remote  string `yaml:"remote"`  // flatpak only
	} `yaml:"packages"`
	AppImages []struct {
		Name   string `yaml:"name"`
		State  string `yaml:"state"`
		URL    string `yaml:"url"`
		SHA256 string `yaml:"sha256"`
	} `yaml:"appimages"`
	Groups []struct {
		Name       string   `yaml:"name"`
		State      string   `yaml:"state"`
		Members    []string `yaml:"members"`
		NotMembers []string `yaml:"not_members"`
	} `yaml:"groups"`
	Users []struct {
		Name   string   `yaml:"name"`
		State  string   `yaml:"state"`
		Shell  string   `yaml:"shell"`
		Groups []string `yaml:"groups"`
	} `yaml:"users"`
	Repos []struct {
		Path       string `yaml:"path"`
		URL        string `yaml:"url"`
		Ref        string `yaml:"ref"`
		Owner      string `yaml:"owner"`
		State      string `yaml:"state"`
		DeployKey  string `yaml:"deploy_key"`  // secret key of the private key
		KnownHosts string `yaml:"known_hosts"` // file relative to the state file
	} `yaml:"repos"`
	Files []struct {
		Path  string `yaml:"path"`
		Owner string `yaml:"owner"`
		Group string `yaml:"group"`
		Mode  string `yaml:"mode"`
		State string `yaml:"state"`
	} `yaml:"files"`
	Sudoers []struct {
		Name     string   `yaml:"name"`
		State    string   `yaml:"state"`
		User     string   `yaml:"user"`
		Group    string   `yaml:"group"`
		Commands []string `yaml:"commands"`
		NoPasswd bool     `yaml:"nopasswd"`
	} `yaml:"sudoers"`
	Containers []struct {
		Name    string            `yaml:"name"`
		State   string            `yaml:"state"`
		Image   string            `yaml:"image"`
		Restart string            `yaml:"restart"`
		Ports   []string          `yaml:"ports"`
		Volumes []string          `yaml:"volumes"`
		Env     map[string]string `yaml:"env"`
		Command []string          `yaml:"command"`
	} `yaml:"containers"`
	Templates []struct {
		Path  string            `yaml:"path"`
		Src   string            `yaml:"src"` // relative to the state file
		Owner string            `yaml:"owner"`
		Group string            `yaml:"group"`
		Mode  string            `yaml:"mode"`
		Vars  map[string]string `yaml:"vars"`
	} `yaml:"templates"`
	EnvFiles []struct {
		Path   string              `yaml:"path"`
		Set    map[string]string   `yaml:"set"`    // may use {{ secret }}
		Ignore []string            `yaml:"ignore"` // variables not reported as unmanaged
		Only   map[string][]string `yaml:"only"`   // variable -> the only hosts that set it
	} `yaml:"env_files"`
	Blocks []struct {
		Path     string   `yaml:"path"`
		Name     string   `yaml:"name"`
		Content  string   `yaml:"content"`
		Comment  string   `yaml:"comment"`
		Position string   `yaml:"position"` // top, bottom (default) or in-place
		Ignore   []string `yaml:"ignore"`   // lines outside the blocks not reported as unmanaged
		Only     []string `yaml:"only"`     // the only hosts that get the block
	} `yaml:"blocks"`
	Commands []struct {
		Name     string   `yaml:"name"`
		Run      string   `yaml:"run"`
		Dir      string   `yaml:"dir"`
		User     string   `yaml:"user"`
		Unless   string   `yaml:"unless"`
		OnChange []string `yaml:"on_change"` // resource IDs as plan prints them
		Always   bool     `yaml:"always"`
		Manual   bool     `yaml:"manual"` // only run with "nxgans run"
	} `yaml:"commands"`
	Compose []struct {
		Name  string            `yaml:"name"`
		State string            `yaml:"state"`
		File  string            `yaml:"file"` // relative to the state file, or to repo when set
		Repo  string            `yaml:"repo"` // path of a repos entry the stack runs from
		Env   map[string]string `yaml:"env"`
		// Timeout bounds "compose up" (a duration like 45m); empty is the
		// module default.
		Timeout string `yaml:"timeout"`
	} `yaml:"compose"`
	// origins names, per section (its yaml name), the state file that holds
	// each entry, in entry order (see decodeState); projectSecret takes the
	// project from it.
	origins map[string][]string
}

// origin is the state file that holds entry i of section, or root.
func (f *stateFile) origin(root, section string, i int) string {
	if o := f.origins[section]; i < len(o) {
		return o[i]
	}
	return root
}

// LoadState reads the desired state and returns resources in a safe order:
// packages (installing one may create users and groups), flatpak apps (flatpak
// itself may be one of those packages), AppImages (curl or wget may be one
// too), groups to create,
// users, group memberships, git repositories (git may be a package, the owner
// a user, and files and templates may write into them), files, templates,
// edits of existing files (env_files and blocks), sudo rules, containers,
// compose stacks, commands (they may react to any earlier resource), and
// finally groups to remove (after users that may reference them were handled).
// Compose files and template sources are relative to the state file.
// Templates are rendered here for host, with secrets, which may be nil when
// no secrets file was given.
func LoadState(path string, secrets ports.Secrets, host templating.Host) ([]ports.Resource, error) {
	return loadState(path, secrets, host, true)
}

// CheckState validates everything in the state file that does not depend on
// a host (syntax, duplicates, referenced files) without rendering templates.
func CheckState(path string) error {
	_, err := loadState(path, nil, templating.Host{}, false)
	return err
}

func loadState(path string, secrets ports.Secrets, host templating.Host, render bool) ([]ports.Resource, error) {
	var f stateFile
	if err := decodeState(path, &f); err != nil {
		return nil, err
	}
	// Values are rendered first, so duplicates are checked on what each host
	// actually gets. What only other hosts get is not rendered for host.
	restore := func() {}
	if render {
		restore = skipOtherHosts(&f, host.Name)
	}
	if err := renderStateValues(path, &f, host, secrets, render); err != nil {
		return nil, err
	}
	restore()
	if err := checkDuplicates(path, f); err != nil {
		return nil, err
	}
	if host.OS == OSWindows {
		return windowsState(path, f, secrets, host, render)
	}
	var packages, flatpaks, appimages, created, memberships, removed, users, repos, files, templates, edits, sudoers, containers, stacks, commands []ports.Resource
	generated := make([][]string, len(f.Repos)) // template paths inside each repo
	repoByPath := map[string]modules.Repo{}     // for compose stacks that run from a repo
	for i, tp := range f.Templates {
		if tp.Src == "" {
			return nil, fmt.Errorf("%s: template for %s needs src", path, tp.Path)
		}
		src, err := readLocal(path, tp.Src, render)
		if err != nil {
			return nil, fmt.Errorf("%s: template for %s: %w", path, tp.Path, err)
		}
		var content []byte
		if render {
			if content, err = templating.Render(context.Background(), tp.Src, src, tp.Vars, host.WithStateFile(f.origin(path, "templates", i)), secrets); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		tpl := modules.Template{Path: tp.Path, Owner: tp.Owner, Group: tp.Group, Mode: tp.Mode, Content: content, Source: tp.Src}
		if i := containingRepo(f, tp.Path); i >= 0 {
			if f.Repos[i].State == modules.StateAbsent {
				return nil, fmt.Errorf("%s: template for %s is inside repo %s, which has state: absent", path, tp.Path, f.Repos[i].Path)
			}
			tpl.Repo, tpl.RepoOwner = f.Repos[i].Path, f.Repos[i].Owner
			// A path inside .git fails in the template's own plan; it must not
			// make the repo itself invalid.
			if rel := strings.TrimPrefix(tp.Path, tpl.Repo+"/"); rel != ".git" && !strings.HasPrefix(rel, ".git/") {
				generated[i] = append(generated[i], rel)
			}
		}
		if tpl.Repo == "" {
			tpl.Dir = createdDir(f, tp.Path)
		}
		templates = append(templates, tpl)
	}
	for _, p := range f.Packages {
		switch p.Manager {
		case "", "system":
			if p.Remote != "" {
				return nil, fmt.Errorf("%s: package %q: remote is only valid with manager: flatpak", path, p.Name)
			}
			packages = append(packages, modules.Package{Name: p.Name, State: p.State, Version: p.Version})
		case "flatpak":
			if p.Version != "" {
				return nil, fmt.Errorf("%s: package %q: version is not supported with manager: flatpak", path, p.Name)
			}
			// Flatpaks go right after system packages, which may install flatpak itself.
			flatpaks = append(flatpaks, modules.Flatpak{Name: p.Name, State: p.State, Remote: p.Remote})
		default:
			return nil, fmt.Errorf("%s: package %q: unknown manager %q (want system or flatpak)", path, p.Name, p.Manager)
		}
	}
	for _, a := range f.AppImages {
		appimages = append(appimages, modules.AppImage{Name: a.Name, State: a.State, URL: a.URL, SHA256: a.SHA256})
	}
	for _, g := range f.Groups {
		grp := modules.Group{Name: g.Name, State: g.State}
		if g.State == modules.StateAbsent {
			removed = append(removed, grp)
			continue
		}
		created = append(created, grp)
		if len(g.Members) > 0 || len(g.NotMembers) > 0 {
			memberships = append(memberships, modules.GroupMembership{Group: g.Name, Members: g.Members, NotMembers: g.NotMembers})
		}
	}
	for _, u := range f.Users {
		users = append(users, modules.User{Name: u.Name, State: u.State, Shell: u.Shell, Groups: u.Groups})
	}
	for i, r := range f.Repos {
		sort.Strings(generated[i])
		repo := modules.Repo{Path: r.Path, URL: r.URL, Ref: r.Ref, Owner: r.Owner, State: r.State, Generated: generated[i]}
		key := modules.RepoKey{Repo: r.Path, Owner: r.Owner}
		if r.DeployKey != "" && r.State == modules.StateAbsent {
			return nil, fmt.Errorf("%s: repo %s: deploy_key is not used with state: absent (its key is removed)", path, r.Path)
		}
		if r.DeployKey != "" {
			var err error
			if key.Key, key.KnownHosts, err = repoKey(path, r.Path, r.URL, r.DeployKey, r.KnownHosts, secrets, render); err != nil {
				return nil, err
			}
			repo.Key = &key
		} else if r.KnownHosts != "" {
			return nil, fmt.Errorf("%s: repo %s: known_hosts is only used with deploy_key", path, r.Path)
		}
		// The key goes first: it is installed before the repo plans again.
		repos = append(repos, key, repo)
		repoByPath[r.Path] = repo
	}
	for _, x := range f.Files {
		files = append(files, modules.File{Path: x.Path, Owner: x.Owner, Group: x.Group, Mode: x.Mode, State: x.State})
	}
	for _, e := range f.EnvFiles {
		if len(e.Set) == 0 {
			return nil, fmt.Errorf("%s: env_files %s: needs set", path, e.Path)
		}
		if err := checkIgnore(path, e.Path, e.Set, e.Ignore); err != nil {
			return nil, err
		}
		set, ignore, err := envOnly(path, e.Path, e.Set, e.Ignore, e.Only, host.Name)
		if err != nil {
			return nil, err
		}
		if len(set) == 0 {
			continue // every variable is for other hosts
		}
		edit := modules.EnvFile{Path: e.Path, Set: set, Ignore: ignore}
		if i := containingRepo(f, e.Path); i >= 0 {
			edit.Repo, edit.RepoOwner = f.Repos[i].Path, f.Repos[i].Owner
		}
		edits = append(edits, edit)
	}
	var leftOut []modules.Block // blocks for other hosts; their ignore lists still count
	for _, b := range f.Blocks {
		top, inPlace, err := blockTop(path, b.Path, b.Name, b.Position)
		if err != nil {
			return nil, err
		}
		keep, err := blockOnly(path, b.Path, b.Only, host.Name)
		if err != nil {
			return nil, err
		}
		edit := modules.Block{Path: b.Path, Name: b.Name, Content: b.Content, Comment: b.Comment, Top: top, InPlace: inPlace, Ignore: b.Ignore}
		if !keep {
			leftOut = append(leftOut, edit)
			continue
		}
		if i := containingRepo(f, b.Path); i >= 0 {
			edit.Repo, edit.RepoOwner = f.Repos[i].Path, f.Repos[i].Owner
		}
		edits = append(edits, edit)
	}
	reportBlocks(edits, leftOut, func(p string) string { return p })
	for _, s := range f.Sudoers {
		sudoers = append(sudoers, modules.Sudoers{Name: s.Name, State: s.State, User: s.User, Group: s.Group, Commands: s.Commands, NoPasswd: s.NoPasswd})
	}
	for _, c := range f.Containers {
		containers = append(containers, modules.Container{Name: c.Name, State: c.State, Image: c.Image, Restart: c.Restart,
			Ports: c.Ports, Volumes: c.Volumes, Env: c.Env, Command: c.Command, Runtime: host.ContainerRuntime, User: host.PodmanUser})
	}
	for _, s := range f.Compose {
		stack := modules.ComposeStack{Name: s.Name, State: s.State, Env: s.Env, Runtime: host.ContainerRuntime, Provider: host.ComposeProvider, User: host.PodmanUser}
		if s.Timeout != "" {
			d, err := time.ParseDuration(s.Timeout)
			switch {
			case err != nil:
				return nil, fmt.Errorf("%s: compose stack %q: timeout %q is not a duration (like 45m or 1h)", path, s.Name, s.Timeout)
			case d <= 0:
				return nil, fmt.Errorf("%s: compose stack %q: timeout must be more than 0", path, s.Name)
			}
			stack.Timeout = d
		}
		if s.Repo != "" {
			repo, ok := repoByPath[s.Repo]
			switch {
			case !ok:
				return nil, fmt.Errorf("%s: compose stack %q: repo %s is not in repos", path, s.Name, s.Repo)
			case repo.State == modules.StateAbsent:
				return nil, fmt.Errorf("%s: compose stack %q: repo %s has state: absent (remove the stack first, then the repo)", path, s.Name, s.Repo)
			case s.File == "":
				return nil, fmt.Errorf("%s: compose stack %q needs file (relative to the repo)", path, s.Name)
			}
			stack.Repo, stack.File = &repo, s.File
			stacks = append(stacks, stack)
			continue
		}
		if s.State != modules.StateAbsent {
			if s.File == "" {
				return nil, fmt.Errorf("%s: compose stack %q needs file", path, s.Name)
			}
			content, err := readLocal(path, s.File, render)
			if err != nil {
				return nil, fmt.Errorf("%s: compose stack %q: %w", path, s.Name, err)
			}
			stack.Compose = content
		}
		stacks = append(stacks, stack)
	}
	for _, c := range f.Commands {
		commands = append(commands, modules.Command{Name: c.Name, Run: c.Run, Dir: c.Dir, User: c.User,
			Unless: c.Unless, OnChange: c.OnChange, Always: c.Always, Manual: c.Manual})
	}
	var all []ports.Resource
	for _, part := range [][]ports.Resource{packages, flatpaks, appimages, created, users, memberships, repos, files, templates, edits, sudoers, containers, stacks, commands, removed} {
		all = append(all, part...)
	}
	if err := checkTriggers(path, all); err != nil {
		return nil, err
	}
	return all, nil
}

// checkTriggers rejects an on_change that names no resource of the state, or
// one that runs later: it could never have changed yet.
func checkTriggers(path string, all []ports.Resource) error {
	at := map[string]int{}
	for i, r := range all {
		at[r.ID()] = i
	}
	for i, r := range all {
		c, ok := r.(modules.Command)
		if !ok {
			continue
		}
		for _, id := range c.OnChange {
			j, found := at[id]
			switch {
			case !found:
				return fmt.Errorf("%s: commands %s: on_change %q is not a resource in this state (use the IDs plan prints, like repo[/srv/app] or compose[shop])", path, c.Name, id)
			case j >= i:
				return fmt.Errorf("%s: commands %s: on_change %q runs after it", path, c.Name, id)
			}
			if t, ok := all[j].(modules.Command); ok && t.Manual {
				return fmt.Errorf("%s: commands %s: on_change %q is a manual command (it only runs with nxgans run, never in apply)", path, c.Name, id)
			}
		}
	}
	return nil
}

// containingRepo returns the index of the deepest repo whose working tree
// contains p, or -1.
// windowsState returns the resources of a Windows host: packages (winget),
// then files, then templates (rendered like on Linux), then env_files and
// blocks. Any other section is refused rather than skipped, so nothing in
// the state is silently ignored.
func windowsState(path string, f stateFile, secrets ports.Secrets, host templating.Host, render bool) ([]ports.Resource, error) {
	sections := []struct {
		name string
		n    int
	}{
		{"users", len(f.Users)}, {"groups", len(f.Groups)}, {"repos", len(f.Repos)},
		{"sudoers", len(f.Sudoers)}, {"appimages", len(f.AppImages)},
		{"containers", len(f.Containers)}, {"compose", len(f.Compose)}, {"commands", len(f.Commands)},
	}
	for _, s := range sections {
		if s.n > 0 {
			return nil, fmt.Errorf("%s: %s is not supported on windows hosts yet (only packages, files, templates, env_files and blocks; use a separate state file for Windows hosts)", path, s.name)
		}
	}
	// Windows paths are case-insensitive: C:\App and c:\app are one entry.
	seen := map[string]string{}
	winPath := func(kind, p string) (string, error) {
		canon, err := modules.WindowsPath(p)
		if err != nil {
			return "", fmt.Errorf("%s: %s %s: %w", path, kind, p, err)
		}
		key := strings.ToLower(canon)
		if first, ok := seen[key]; ok {
			return "", fmt.Errorf("%s: duplicate file entry %q (Windows paths are case-insensitive; same as %q)", path, p, first)
		}
		seen[key] = p
		return canon, nil
	}
	inherited := func(kind, p, group, mode string) error {
		for _, x := range []struct{ field, value string }{{"mode", mode}, {"group", group}} {
			if x.value != "" {
				return fmt.Errorf("%s: %s %s: %s is not supported on windows hosts (permissions are inherited from the parent folder)", path, kind, p, x.field)
			}
		}
		return nil
	}
	var files []ports.Resource
	for _, x := range f.Files {
		canon, err := winPath("file", x.Path)
		if err != nil {
			return nil, err
		}
		if err := inherited("file", canon, x.Group, x.Mode); err != nil {
			return nil, err
		}
		files = append(files, modules.WinFile{Path: canon, Owner: x.Owner, State: x.State})
	}
	var templates []ports.Resource
	for i, tp := range f.Templates {
		if tp.Src == "" {
			return nil, fmt.Errorf("%s: template for %s needs src", path, tp.Path)
		}
		canon, err := winPath("template", tp.Path)
		if err != nil {
			return nil, err
		}
		if err := inherited("template", canon, tp.Group, tp.Mode); err != nil {
			return nil, err
		}
		src, err := readLocal(path, tp.Src, render)
		if err != nil {
			return nil, fmt.Errorf("%s: template for %s: %w", path, tp.Path, err)
		}
		var content []byte
		if render {
			if content, err = templating.Render(context.Background(), tp.Src, src, tp.Vars, host.WithStateFile(f.origin(path, "templates", i)), secrets); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		templates = append(templates, modules.WinTemplate{Path: canon, Owner: tp.Owner, Content: content, Source: tp.Src, Dir: winCreatedDir(f, canon)})
	}
	edits, err := windowsEdits(path, f, seen, host.Name)
	if err != nil {
		return nil, err
	}
	var res []ports.Resource
	for _, p := range f.Packages {
		switch p.Manager {
		case "", "system":
			res = append(res, modules.WinPackage{Name: p.Name, State: p.State, Version: p.Version})
		default:
			return nil, fmt.Errorf("%s: package %q: manager %s is not available on windows hosts (packages there are installed with winget)", path, p.Name, p.Manager)
		}
	}
	return append(append(append(res, files...), templates...), edits...), nil
}

// blockTop checks the name and position of a blocks entry and reports
// whether a new block goes at the top, or around its lines where they are
// (in-place).
func blockTop(path, file, name, position string) (top, inPlace bool, err error) {
	if name == "" {
		return false, false, fmt.Errorf("%s: blocks %s: needs name", path, file)
	}
	if position != "" && position != "top" && position != "bottom" && position != "in-place" {
		return false, false, fmt.Errorf("%s: blocks %s: position must be top, bottom or in-place, got %q", path, file, position)
	}
	return position == "top", position == "in-place", nil
}

// envOnly checks the only map of an env_files entry and returns the set and
// ignore lists for host: a variable that only other hosts set is left out of
// set and ignored, so it is neither written nor reported as unmanaged.
func envOnly(path, file string, set map[string]string, ignore []string, only map[string][]string, host string) (map[string]string, []string, error) {
	keys := make([]string, 0, len(only))
	for k := range only {
		keys = append(keys, k)
	}
	slices.Sort(keys) // deterministic first error and ignore order
	for _, k := range keys {
		if _, ok := set[k]; !ok {
			return nil, nil, fmt.Errorf("%s: env_files %s: only %s is not in set", path, file, k)
		}
		if err := checkHosts(only[k]); err != nil {
			return nil, nil, fmt.Errorf("%s: env_files %s: only %s %w", path, file, k, err)
		}
	}
	var out map[string]string
	for _, k := range keys {
		if slices.Contains(only[k], host) {
			continue
		}
		if out == nil {
			out = maps.Clone(set)
			ignore = append([]string{}, ignore...)
		}
		delete(out, k)
		ignore = append(ignore, k)
	}
	if out == nil {
		return set, ignore, nil
	}
	return out, ignore, nil
}

// skipOtherHosts empties, before the state is rendered for host, the set
// values and block contents that only: gives to other hosts (they may use
// secrets that only those hosts have), and returns a function that puts them
// back as written; envOnly and blockOnly then leave them out for host.
// CheckState still parses them.
func skipOtherHosts(f *stateFile, host string) func() {
	var held []func()
	for i := range f.EnvFiles {
		e := &f.EnvFiles[i]
		for k, hosts := range e.Only {
			v, ok := e.Set[k]
			if !ok || len(hosts) == 0 || slices.Contains(hosts, host) {
				continue
			}
			e.Set[k] = ""
			held = append(held, func() { e.Set[k] = v })
		}
	}
	for i := range f.Blocks {
		b := &f.Blocks[i]
		if len(b.Only) == 0 || slices.Contains(b.Only, host) {
			continue
		}
		content := b.Content
		b.Content = ""
		held = append(held, func() { b.Content = content })
	}
	return func() {
		for _, put := range held {
			put()
		}
	}
}

// blockOnly checks the only list of a blocks entry and reports whether host
// gets the block.
func blockOnly(path, file string, only []string, host string) (bool, error) {
	if only == nil {
		return true, nil
	}
	if err := checkHosts(only); err != nil {
		return false, fmt.Errorf("%s: blocks %s: only %w", path, file, err)
	}
	return slices.Contains(only, host), nil
}

func checkHosts(hosts []string) error {
	if len(hosts) == 0 {
		return errors.New("has no hosts")
	}
	for _, h := range hosts {
		if strings.TrimSpace(h) == "" {
			return errors.New("has an empty host name")
		}
	}
	return nil
}

// windowsEdits returns the env_files and blocks of a Windows host. written
// holds the lower-case paths of files and templates: an edit of one of them
// is refused, as on Linux, and so are entries that differ only in case.
// host is the inventory name of the host, for only.
func windowsEdits(path string, f stateFile, written map[string]string, host string) ([]ports.Resource, error) {
	var edits []ports.Resource
	seen := map[string]string{}
	canon := func(kind, p, key string) (string, error) {
		c, err := modules.WindowsPath(p)
		if err != nil {
			return "", fmt.Errorf("%s: %s %s: %w", path, kind, p, err)
		}
		if _, ok := written[strings.ToLower(c)]; ok {
			return "", fmt.Errorf("%s: %s %s: the path is also written by files or templates", path, kind, p)
		}
		k := kind + "\x00" + strings.ToLower(c) + key // names keep their case, as on Linux
		if first, ok := seen[k]; ok {
			entry := map[string]string{"env_files": "env_files", "blocks": "block"}[kind]
			return "", fmt.Errorf("%s: duplicate %s entry %q (Windows paths are case-insensitive; same as %q)", path, entry, p+key, first)
		}
		seen[k] = p + key
		return c, nil
	}
	for _, e := range f.EnvFiles {
		if len(e.Set) == 0 {
			return nil, fmt.Errorf("%s: env_files %s: needs set", path, e.Path)
		}
		if err := checkIgnore(path, e.Path, e.Set, e.Ignore); err != nil {
			return nil, err
		}
		set, ignore, err := envOnly(path, e.Path, e.Set, e.Ignore, e.Only, host)
		if err != nil {
			return nil, err
		}
		c, err := canon("env_files", e.Path, "")
		if err != nil {
			return nil, err
		}
		if len(set) == 0 {
			continue // every variable is for other hosts
		}
		edits = append(edits, modules.EnvFile{Path: c, Set: set, Ignore: ignore, Windows: true})
	}
	var leftOut []modules.Block // blocks for other hosts; their ignore lists still count
	for _, b := range f.Blocks {
		top, inPlace, err := blockTop(path, b.Path, b.Name, b.Position)
		if err != nil {
			return nil, err
		}
		keep, err := blockOnly(path, b.Path, b.Only, host)
		if err != nil {
			return nil, err
		}
		c, err := canon("blocks", b.Path, "#"+b.Name)
		if err != nil {
			return nil, err
		}
		edit := modules.Block{Path: c, Name: b.Name, Content: b.Content, Comment: b.Comment, Top: top, InPlace: inPlace, Ignore: b.Ignore, Windows: true}
		if !keep {
			leftOut = append(leftOut, edit)
			continue
		}
		edits = append(edits, edit)
	}
	reportBlocks(edits, leftOut, strings.ToLower) // Windows paths ignore case
	return edits, nil
}

// checkIgnore refuses an empty ignore item and a variable both set and ignored.
func checkIgnore(path, file string, set map[string]string, ignore []string) error {
	for _, k := range ignore {
		if strings.TrimSpace(k) == "" {
			return fmt.Errorf("%s: env_files %s: ignore has an empty item", path, file)
		}
		if _, ok := set[k]; ok {
			return fmt.Errorf("%s: env_files %s: %s is in both set and ignore", path, file, k)
		}
	}
	return nil
}

// reportBlocks makes the first block of each file (paths compared after key)
// report the lines outside every block, ignoring the lines that any block of
// that file lists in ignore, leftOut (blocks for other hosts) included; the
// other blocks of the file report nothing.
func reportBlocks(edits []ports.Resource, leftOut []modules.Block, key func(string) string) {
	first := map[string]int{}
	for i, r := range edits {
		b, ok := r.(modules.Block)
		if !ok {
			continue
		}
		k := key(b.Path)
		j, seen := first[k]
		if !seen {
			first[k] = i
			b.Report, b.Ignore = true, append([]string{}, b.Ignore...)
			edits[i] = b
			j = i
		}
		head := edits[j].(modules.Block)
		if seen {
			head.Ignore = addIgnore(head.Ignore, b.Ignore, false)
		}
		if b.InPlace {
			// Its lines are managed: until apply wraps them they are still
			// outside every block, and must not be reported as unmanaged.
			head.Ignore = addIgnore(head.Ignore, strings.Split(b.Content, "\n"), true)
		}
		edits[j] = head
	}
	for _, b := range leftOut {
		j, ok := first[key(b.Path)]
		if !ok {
			continue // no block of that file on this host: nothing reports
		}
		head := edits[j].(modules.Block)
		head.Ignore = addIgnore(head.Ignore, b.Ignore, false)
		edits[j] = head
	}
}

// addIgnore adds the lines that ignore lacks: ignore items as written, or the
// lines of a block's content trimmed, blank ones left out.
func addIgnore(ignore, lines []string, content bool) []string {
	for _, line := range lines {
		if content {
			if line = strings.TrimSpace(line); line == "" {
				continue
			}
		}
		if !slices.Contains(ignore, line) {
			ignore = append(ignore, line)
		}
	}
	return ignore
}

// winCreatedDir returns the folder that contains the Windows path p when a
// files entry with state: directory creates it (files run before templates),
// or "".
func winCreatedDir(f stateFile, p string) string {
	dir := modules.WinParent(p)
	for _, e := range f.Files {
		if canon, err := modules.WindowsPath(e.Path); err == nil && e.State == modules.StateDirectory && strings.EqualFold(canon, dir) {
			return canon
		}
	}
	return ""
}

// createdDir returns the parent directory of p when a files entry with
// state: directory creates it (files run before templates), or "".
func createdDir(f stateFile, p string) string {
	dir := pathpkg.Dir(p)
	for _, e := range f.Files {
		if e.State == modules.StateDirectory && pathpkg.Clean(e.Path) == dir {
			return dir
		}
	}
	return ""
}

func containingRepo(f stateFile, p string) int {
	best := -1
	for i, r := range f.Repos {
		if r.Path != "" && strings.HasPrefix(p, strings.TrimSuffix(r.Path, "/")+"/") && (best < 0 || len(r.Path) > len(f.Repos[best].Path)) {
			best = i
		}
	}
	return best
}

// checkDuplicates rejects two entries for the same resource: they would undo
// each other on every apply.
func checkDuplicates(path string, f stateFile) error {
	seen := map[string]bool{}
	check := func(kind, key string) error {
		id := kind + "[" + key + "]"
		if seen[id] {
			return fmt.Errorf("%s: duplicate %s entry %q", path, kind, key)
		}
		seen[id] = true
		return nil
	}
	for _, p := range f.Packages {
		kind := "package"
		if p.Manager == "flatpak" {
			kind = "flatpak"
		}
		if err := check(kind, p.Name); err != nil {
			return err
		}
	}
	for _, a := range f.AppImages {
		if err := check("appimage", a.Name); err != nil {
			return err
		}
	}
	for _, g := range f.Groups {
		if err := check("group", g.Name); err != nil {
			return err
		}
	}
	for _, u := range f.Users {
		if err := check("user", u.Name); err != nil {
			return err
		}
	}
	for _, r := range f.Repos {
		if err := check("repo", r.Path); err != nil {
			return err
		}
	}
	for _, x := range f.Files {
		if err := check("file", x.Path); err != nil {
			return err
		}
	}
	for _, tp := range f.Templates {
		if err := check("file", tp.Path); err != nil { // a path is managed by one entry only
			return err
		}
	}
	// Edits change part of a file; a files or templates entry would rewrite it whole.
	for _, e := range f.EnvFiles {
		if seen["file["+e.Path+"]"] {
			return fmt.Errorf("%s: env_files %s: the path is also written by files or templates", path, e.Path)
		}
		if err := check("env_files", e.Path); err != nil {
			return err
		}
	}
	for _, b := range f.Blocks {
		if seen["file["+b.Path+"]"] {
			return fmt.Errorf("%s: blocks %s: the path is also written by files or templates", path, b.Path)
		}
		if err := check("block", b.Path+"#"+b.Name); err != nil {
			return err
		}
	}
	for _, s := range f.Sudoers {
		if err := check("sudoers", s.Name); err != nil {
			return err
		}
	}
	for _, c := range f.Containers {
		if err := check("container", c.Name); err != nil {
			return err
		}
	}
	for _, s := range f.Compose {
		if err := check("compose", s.Name); err != nil {
			return err
		}
	}
	for _, c := range f.Commands {
		if err := check("command", c.Name); err != nil {
			return err
		}
	}
	return nil
}

// repoKey reads the deploy key of a private repo from the secrets and its
// host keys from knownHosts (relative to the state file), or GitHub's
// published keys for github.com. Without render (CheckState) the secret is
// not read. Errors never include the key.
func repoKey(state, repo, url, secret, knownHosts string, secrets ports.Secrets, render bool) (key, hosts []byte, err error) {
	where := fmt.Sprintf("%s: repo %s", state, repo)
	if _, ok := modules.RepoSSHHost(url); !ok {
		return nil, nil, fmt.Errorf("%s: url must be ssh (git@host:org/app.git or ssh://git@host/org/app.git) when deploy_key is set", where)
	}
	if knownHosts != "" {
		if hosts, err = readLocal(state, knownHosts, render); err != nil {
			return nil, nil, fmt.Errorf("%s: known_hosts: %w", where, err)
		}
	} else if host, ok := modules.RepoSSHHost(url); ok && host == "github.com" {
		hosts = []byte(modules.GitHubKnownHosts)
	} else if ok {
		return nil, nil, fmt.Errorf("%s: known_hosts is required for %s (a file with its ssh host keys, e.g. from ssh-keyscan checked against the provider)", where, host)
	}
	if !render {
		return []byte{}, hosts, nil
	}
	if secrets == nil {
		return nil, nil, fmt.Errorf("%s: deploy_key needs a secrets file (use --secrets)", where)
	}
	value, err := secrets.Secret(context.Background(), secret)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: deploy_key %q: %w", where, secret, err)
	}
	if !strings.HasSuffix(value, "\n") { // ssh rejects a key without its final newline
		value += "\n"
	}
	return []byte(value), hosts, nil
}

// readLocal reads a file referenced by the state, relative to it. Without
// render (CheckState) a path that depends on the host ("{{" in it) is not read:
// it is read for each host once the state is rendered.
func readLocal(state, p string, render bool) ([]byte, error) {
	if !render && strings.Contains(p, "{{") {
		return nil, nil
	}
	return os.ReadFile(relativeTo(state, p))
}

// relativeTo resolves p against the directory of the file base.
func relativeTo(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(filepath.Dir(base), p)
}

// readVarsFile reads a host vars_file, relative to the inventory: a map of
// string variables. Nested maps are joined with dots (hola: {perro: x} is
// hola.perro), which templates read as {{ .Host.Vars.hola.perro }}. An empty
// file has no variables.
func readVarsFile(inventory, file string) (map[string]string, error) {
	data, err := os.ReadFile(relativeTo(inventory, file))
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, err
	}
	root := resolveAlias(doc.Content[0])
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return nil, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("want a map of variables (key: value), got %s", nodeKind(root))
	}
	vars := map[string]string{}
	lines := map[string]int{} // line where each key was set
	return vars, flattenVars(root, "", vars, lines)
}

// flattenVars adds the scalars of the mapping m to vars, keyed by their path
// joined with dots.
func flattenVars(m *yaml.Node, prefix string, vars map[string]string, lines map[string]int) error {
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], resolveAlias(m.Content[i+1])
		if k.Tag == "!!merge" {
			return fmt.Errorf("line %d: merge keys (<<) are not supported; write the variables out", k.Line)
		}
		key := k.Value
		if prefix != "" {
			key = prefix + "." + k.Value
		}
		switch v.Kind {
		case yaml.MappingNode:
			if err := flattenVars(v, key, vars, lines); err != nil {
				return err
			}
			continue
		case yaml.SequenceNode:
			return fmt.Errorf("line %d: %s is a list; use one string per key", k.Line, key)
		}
		if first, ok := lines[key]; ok {
			return fmt.Errorf("line %d: %s is already set on line %d", k.Line, key, first)
		}
		lines[key] = k.Line
		if v.Tag == "!!null" {
			vars[key] = ""
		} else {
			vars[key] = v.Value
		}
	}
	return nil
}

// checkVarPaths rejects a variable that is both a value and the parent of
// another one (db and db.host): {{ .Host.Vars.db.host }} could not be read.
func checkVarPaths(vars map[string]string) error {
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys) // report the same error on every run
	for _, k := range keys {
		for i := range k {
			if k[i] != '.' {
				continue
			}
			if _, ok := vars[k[:i]]; ok {
				return fmt.Errorf("variable %s has a value and also %s (a variable cannot be a value and a group of values; rename one)", k[:i], k)
			}
		}
	}
	return nil
}

func resolveAlias(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func nodeKind(n *yaml.Node) string {
	switch n.Kind {
	case yaml.SequenceNode:
		return "a list"
	case yaml.ScalarNode:
		return "a single value"
	}
	return "something else"
}

func decode(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func expand(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func first(vals ...int) int {
	for _, v := range vals {
		if v != 0 {
			return v
		}
	}
	return 0
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
