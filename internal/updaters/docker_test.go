package updaters

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPullableRef(t *testing.T) {
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{"nginx:latest", "nginx:latest", true},
		{"ghcr.io/owner/app:v1.2.3", "ghcr.io/owner/app:v1.2.3", true},
		{"registry:5000/team/app", "registry:5000/team/app", true},
		{"sha256:0123456789abcdef", "", false},
		{"nginx@sha256:0123456789abcdef", "", false},
		{"0123456789ab", "", false},
		{"<none>", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := pullableRef(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("pullableRef(%q) = (%q, %v), want (%q, %v)", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestContainerImageRefs(t *testing.T) {
	containers := []dockerContainer{
		{Name: "web", Image: "nginx:latest"},
		{Name: "web2", Image: "nginx:latest"},
		{Name: "db", Image: "postgres:16"},
		{Name: "pinned", Image: "sha256:0123456789abcdef"},
		{Name: "local", Image: "my-build:dev"},
	}
	got := containerImageRefs(containers)
	want := []string{"my-build:dev", "nginx:latest", "postgres:16"}
	if len(got) != len(want) {
		t.Fatalf("containerImageRefs() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("containerImageRefs() = %v, want %v", got, want)
		}
	}
}

func TestParseDockerContainers(t *testing.T) {
	out := "web\tnginx:latest\n\nmalformed-line\ndb\tpostgres:16\nweb2\t nginx:latest \n"
	got := parseDockerContainers(out)
	want := []dockerContainer{
		{Name: "db", Image: "postgres:16"},
		{Name: "web", Image: "nginx:latest"},
		{Name: "web2", Image: "nginx:latest"},
	}
	if len(got) != len(want) {
		t.Fatalf("parseDockerContainers() = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parseDockerContainers() = %+v, want %+v", got, want)
		}
	}
}

func TestComposeProjectsFromDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UPALL_COMPOSE_DIRS", dir)
	t.Setenv("UPALL_COMPOSE_FILES", "")

	projects := composeProjects()
	if len(projects) != 1 {
		t.Fatalf("expected 1 project, got %d: %+v", len(projects), projects)
	}
	if projects[0].Dir != dir {
		t.Fatalf("project dir = %q, want %q", projects[0].Dir, dir)
	}
	if len(projects[0].Files) != 0 {
		t.Fatalf("directory project should not pin files, got %v", projects[0].Files)
	}
}

func TestComposeProjectsFromFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(file, []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UPALL_COMPOSE_DIRS", "")
	t.Setenv("UPALL_COMPOSE_FILES", file)

	projects := composeProjects()
	if len(projects) != 1 {
		t.Fatalf("expected 1 project, got %d: %+v", len(projects), projects)
	}
	if projects[0].Dir != dir {
		t.Fatalf("project dir = %q, want %q", projects[0].Dir, dir)
	}
	if len(projects[0].Files) != 1 || projects[0].Files[0] != "docker-compose.yml" {
		t.Fatalf("project files = %v, want [docker-compose.yml]", projects[0].Files)
	}
}

func TestComposeProjectsIgnoresMissingPaths(t *testing.T) {
	t.Setenv("UPALL_COMPOSE_DIRS", filepath.Join(t.TempDir(), "does-not-exist"))
	t.Setenv("UPALL_COMPOSE_FILES", filepath.Join(t.TempDir(), "missing.yml"))

	if projects := composeProjects(); len(projects) != 0 {
		t.Fatalf("expected no projects for missing paths, got %+v", projects)
	}
}

func TestSplitConfigList(t *testing.T) {
	got := splitConfigList(` "C:\a b", '/opt/x'; /srv/y `)
	want := []string{`C:\a b`, `/opt/x`, `/srv/y`}
	if len(got) != len(want) {
		t.Fatalf("splitConfigList() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("splitConfigList() = %v, want %v", got, want)
		}
	}
	if got := splitConfigList("   "); got != nil {
		t.Fatalf("splitConfigList(blank) = %v, want nil", got)
	}
}
