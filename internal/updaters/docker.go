package updaters

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hellenicdev/upall/internal/runner"
)

// dockerUpdaters covers Docker image pulls and opt-in Compose projects.
//
// Docker containers are immutable: there is no safe generic "patch" for a
// running container. The correct update path is to pull a newer image and
// recreate the container from the same config. For Compose projects we can do
// that reliably with `docker compose pull && docker compose up -d`.
func dockerUpdaters() []Updater {
	return []Updater{
		{
			Name:        "docker-images",
			Description: "Pull newer images used by local containers (no restart)",
			Detect:      func() bool { return has("docker") && dockerDaemonUp() },
			Command:     "docker pull <image> for each image used by a container",
			Run:         updateDockerImages,
		},
		{
			Name:        "docker-compose",
			Description: "Update Compose projects from UPALL_COMPOSE_DIRS/FILES (pull + recreate)",
			Detect: func() bool {
				name, _ := composeCommandName()
				return has("docker") && dockerDaemonUp() && len(composeProjects()) > 0 && name != ""
			},
			Command: "docker compose pull && docker compose up -d --no-build (per configured project)",
			Risk:    "restarts containers",
			Run:     updateComposeProjects,
		},
	}
}

func dockerDaemonUp() bool {
	return quickOK("docker", "info", "--format", "{{.ServerVersion}}")
}

// composeCommandName returns the compose binary plus any subcommand prefix:
// Docker Compose v2 ("docker" + ["compose"]) or standalone ("docker-compose").
func composeCommandName() (string, []string) {
	if quickOK("docker", "compose", "version") {
		return "docker", []string{"compose"}
	}
	if runner.LookPath("docker-compose") {
		return "docker-compose", nil
	}
	return "", nil
}

type composeProject struct {
	Dir   string
	Files []string
}

// composeProjects reads opt-in configuration. Upall never scans the filesystem
// for Compose files automatically: updating the wrong project could be
// disruptive.
//
// UPALL_COMPOSE_DIRS: directories containing compose.yaml/docker-compose.yml
// UPALL_COMPOSE_FILES: explicit Compose file paths (comma or semicolon separated)
func composeProjects() []composeProject {
	byDir := map[string][]string{}

	addDir := func(raw string) {
		p := expandHome(strings.TrimSpace(raw))
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if !dirExists(p) {
			return
		}
		if _, ok := byDir[p]; !ok {
			byDir[p] = nil
		}
	}

	addFile := func(raw string) {
		p := expandHome(strings.TrimSpace(raw))
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if !fileExists(p) {
			return
		}
		dir := filepath.Dir(p)
		byDir[dir] = append(byDir[dir], filepath.Base(p))
	}

	for _, item := range splitConfigList(os.Getenv("UPALL_COMPOSE_DIRS")) {
		addDir(item)
	}
	for _, item := range splitConfigList(os.Getenv("UPALL_COMPOSE_FILES")) {
		addFile(item)
	}

	var projects []composeProject
	for dir, files := range byDir {
		sort.Strings(files)
		projects = append(projects, composeProject{Dir: dir, Files: files})
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Dir < projects[j].Dir })
	return projects
}

func splitConfigList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(strings.TrimSpace(p), `"'`)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func updateDockerImages(ctx context.Context) (string, error) {
	containers, err := dockerContainers(ctx)
	if err != nil {
		return "", err
	}
	if len(containers) == 0 {
		return "No Docker containers found; no images to pull.", nil
	}

	refs := containerImageRefs(containers)
	var combined strings.Builder
	var firstErr error
	failed := 0
	for _, ref := range refs {
		fmt.Fprintf(&combined, "$ docker pull %s\n", ref)
		pullOut, pullErr := runCmd(ctx, "docker", "pull", ref)
		if pullOut != "" {
			combined.WriteString(pullOut)
			combined.WriteString("\n")
		}
		if pullErr != nil {
			failed++
			if firstErr == nil {
				firstErr = fmt.Errorf("failed to pull %s: %w", ref, pullErr)
			}
		}
	}
	fmt.Fprintf(&combined, "\n%d/%d image(s) pulled successfully.\n", len(refs)-failed, len(refs))

	stale := staleContainers(ctx, containers)
	if len(stale) == 0 {
		combined.WriteString("No running container uses an outdated image.\n")
	} else {
		combined.WriteString("Containers still using an older image (restarting is not enough — recreate them):\n")
		for _, c := range stale {
			fmt.Fprintf(&combined, "  - %s (%s)\n", c.Name, c.Image)
		}
		combined.WriteString("Recreate them yourself (for example `docker compose up -d <service>`) when convenient.\n")
	}

	if failed > 0 {
		return combined.String(), &partialError{err: firstErr, output: combined.String()}
	}
	return combined.String(), nil
}

type dockerContainer struct {
	Name  string
	Image string
}

func dockerContainers(ctx context.Context) ([]dockerContainer, error) {
	out, err := runCmd(ctx, "docker", "ps", "-a", "--format", "{{.Names}}\t{{.Image}}")
	if err != nil {
		return nil, err
	}
	return parseDockerContainers(out), nil
}

func parseDockerContainers(out string) []dockerContainer {
	var containers []dockerContainer
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		image := strings.TrimSpace(parts[1])
		if name == "" || image == "" {
			continue
		}
		containers = append(containers, dockerContainer{Name: name, Image: image})
	}
	sort.Slice(containers, func(i, j int) bool { return containers[i].Name < containers[j].Name })
	return containers
}

// containerImageRefs returns the pullable image references used by containers,
// skipping image IDs and untagged images.
func containerImageRefs(containers []dockerContainer) []string {
	seen := map[string]bool{}
	var refs []string
	for _, c := range containers {
		ref, ok := pullableRef(c.Image)
		if !ok || seen[ref] {
			continue
		}
		seen[ref] = true
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	return refs
}

func pullableRef(image string) (string, bool) {
	image = strings.TrimSpace(image)
	if image == "" || image == "<none>" {
		return "", false
	}
	if strings.HasPrefix(image, "sha256:") {
		return "", false
	}
	if strings.Contains(image, "@sha256:") {
		return "", false
	}
	// A bare image ID (12+ hex chars, no registry/tag) is not pullable.
	if !strings.Contains(image, "/") && !strings.Contains(image, ":") && isHex(image) {
		return "", false
	}
	return image, true
}

func isHex(s string) bool {
	if len(s) < 12 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}

// staleContainers compares each container's image ID with the ID its image
// reference currently points at. A mismatch means `docker pull` brought in a
// newer image while the container still runs the old one.
func staleContainers(ctx context.Context, containers []dockerContainer) []dockerContainer {
	var stale []dockerContainer
	imageIDs := map[string]string{}
	for _, c := range containers {
		ref, ok := pullableRef(c.Image)
		if !ok {
			continue
		}
		current, ok := imageIDs[ref]
		if !ok {
			out, err := runCmd(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", ref)
			if err == nil {
				current = strings.TrimSpace(out)
			}
			imageIDs[ref] = current
		}
		if current == "" {
			continue
		}
		out, err := runCmd(ctx, "docker", "inspect", "--format", "{{.Image}}", c.Name)
		if err != nil {
			continue
		}
		if strings.TrimSpace(out) != current {
			stale = append(stale, c)
		}
	}
	return stale
}

func updateComposeProjects(ctx context.Context) (string, error) {
	projects := composeProjects()
	if len(projects) == 0 {
		return "No Compose projects configured. Set UPALL_COMPOSE_DIRS or UPALL_COMPOSE_FILES.", nil
	}
	name, prefix := composeCommandName()
	if name == "" {
		return "", fmt.Errorf("docker compose is not available")
	}

	var combined strings.Builder
	var firstErr error
	failedProjects := 0
	for _, p := range projects {
		args := append([]string{}, prefix...)
		for _, f := range p.Files {
			args = append(args, "-f", f)
		}
		pullArgs := append(append([]string{}, args...), "pull")
		upArgs := append(append([]string{}, args...), "up", "-d", "--no-build")

		fmt.Fprintf(&combined, "\n===== %s =====\n$ %s %s\n", p.Dir, name, strings.Join(pullArgs, " "))
		pullOut, pullErr := runCmdInDir(ctx, p.Dir, name, pullArgs...)
		if pullOut != "" {
			combined.WriteString(pullOut)
			combined.WriteString("\n")
		}

		fmt.Fprintf(&combined, "$ %s %s\n", name, strings.Join(upArgs, " "))
		upOut, upErr := runCmdInDir(ctx, p.Dir, name, upArgs...)
		if upOut != "" {
			combined.WriteString(upOut)
			combined.WriteString("\n")
		}

		if pullErr != nil || upErr != nil {
			failedProjects++
			if firstErr == nil {
				if pullErr != nil {
					firstErr = fmt.Errorf("%s: compose pull failed: %w", p.Dir, pullErr)
				} else {
					firstErr = fmt.Errorf("%s: compose up failed: %w", p.Dir, upErr)
				}
			}
		}
	}
	fmt.Fprintf(&combined, "\n%d/%d Compose project(s) updated successfully.", len(projects)-failedProjects, len(projects))
	if failedProjects > 0 {
		return combined.String(), &partialError{err: firstErr, output: combined.String()}
	}
	return combined.String(), nil
}
