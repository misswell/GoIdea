package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mayoi/internal/openidea"
)

type remoteRecentWorkspaceHost struct {
	fakeWorkspaceHost
	focusOK bool
}

func (h *remoteRecentWorkspaceHost) FocusOpenProject(_ *Model, location string) bool {
	h.focusedProject = location
	return h.focusOK
}

func TestRemoteRecentUsesNativeWindowPolicy(t *testing.T) {
	tests := []struct {
		location string
		want     string
	}{
		{"ssh://build%20host/srv/My Project", "ssh://build%20host/srv/My Project"},
		{`\\WSL.LOCALHOST\Ubuntu\home\user\app`, "wsl://Ubuntu/home/user/app"},
		{"devcontainer://%2FUsers%2Fme%2Fapp:project.json/workspaces/app",
			"devcontainer://%2FUsers%2Fme%2Fapp:project.json/workspaces/app"},
	}
	for _, test := range tests {
		t.Run(test.want, func(t *testing.T) {
			for _, focusOK := range []bool{true, false} {
				host := &remoteRecentWorkspaceHost{
					fakeWorkspaceHost: fakeWorkspaceHost{windows: 1, openProjectOK: true},
					focusOK:           focusOK,
				}
				m := &Model{workspaceHost: host}
				m.prefs.System.OpenProjectIn = "new"
				m.setRoot(t.TempDir())
				m.openRecentHook = func(string, func()) bool {
					t.Fatal("remote recent used the local recent opener")
					return false
				}
				m.OpenRecentProject(test.location)
				if host.focusedProject != test.want || m.recentOpenInFlight != "" {
					t.Fatalf("focus = %q, recent in flight = %q", host.focusedProject, m.recentOpenInFlight)
				}
				if focusOK && len(host.openProject) != 0 || !focusOK && !reflect.DeepEqual(host.openProject, []string{test.want}) {
					t.Fatalf("focus = %v, opened window = %q", focusOK, host.openProject)
				}
			}
		})
	}
}

func TestContainerRecentChecksTheLocalFolderBeforeConnecting(t *testing.T) {
	localFolder := filepath.Join(t.TempDir(), "local project")
	root := "/workspaces/app"
	target := openidea.RemoteTarget{Kind: openidea.RemoteTargetDevContainer, Folder: localFolder}
	location := remoteProjectLocation(target, root)
	rpc := make(chan string, 1)
	callback := make(chan func(), 1)
	m := &Model{
		recents: []RecentProject{{Path: location, Name: "app"}},
		postHook: func(fn func()) {
			callback <- fn
		},
		invokeHook: func(_ context.Context, command string, args any) (json.RawMessage, error) {
			if command != "project_trust_status" {
				return nil, fmt.Errorf("unexpected RPC %s", command)
			}
			rpc <- args.(map[string]any)["path"].(string)
			return json.RawMessage(`{"trusted":false}`), nil
		},
	}
	m.OpenRecentProject(location)
	run := m.remote.connection
	if run == nil || m.remote.pendingTarget != target || m.remote.pendingPath != root {
		t.Fatalf("pending target = %+v, path = %q", m.remote.pendingTarget, m.remote.pendingPath)
	}
	select {
	case fn := <-callback:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("remote recent did not finish the local trust check")
	}
	<-run.done
	select {
	case checked := <-rpc:
		if checked != localFolder {
			t.Fatalf("checked trust for %q, want %q", checked, localFolder)
		}
	default:
		t.Fatal("project trust was not checked")
	}
	if m.remote.busy || m.remote.connectErr != "Trust the local project before starting its dev container." {
		t.Fatalf("busy = %v, remote error = %q", m.remote.busy, m.remote.connectErr)
	}
	if len(m.recents) != 1 || len(m.notify.items) != 1 {
		t.Fatalf("recent or its failure was lost: %+v, %+v", m.recents, m.notify.items)
	}
}

func TestRemoteRecentStartupPreservesTargetAndServerPaths(t *testing.T) {
	target := openidea.RemoteTarget{Kind: openidea.RemoteTargetSSH, Config: "build:team"}
	remote := &openidea.RemoteSession{Target: target, Root: "/srv/app"}
	session := Session{Root: remote.Root, Remote: remote, Files: []string{"/srv/app/Main.java"}}
	location := remoteProjectLocation(target, remote.Root)
	files := []string{"/srv/app/Other.java", "/srv/app/./Other.java", "/srv/app-other/Outside.java"}
	explicit := chooseStartup(location, files, session, false, true)
	if explicit.remote == nil || explicit.remote.Target != target || explicit.root != remote.Root ||
		!reflect.DeepEqual(explicit.files, []string{"/srv/app/Other.java"}) {
		t.Fatalf("explicit startup = %+v", explicit)
	}
	restored := chooseStartup(location, nil, session, true, false)
	if restored.remote != remote || !reflect.DeepEqual(restored.files, session.Files) {
		t.Fatalf("workspace restore = %+v", restored)
	}
	newTarget := chooseStartup("ssh://other/srv/app", nil, session, true, false)
	if newTarget.remote == nil || newTarget.remote.Target.Config != "other" || len(newTarget.files) != 0 {
		t.Fatalf("different host startup inherited files: %+v", newTarget)
	}
	legacy := chooseStartup(`\\wsl$\Ubuntu\srv\app`, nil, session, false, true)
	if legacy.remote == nil || legacy.remote.Target.Distro != "Ubuntu" || legacy.root != "/srv/app" {
		t.Fatalf("legacy WSL startup = %+v", legacy)
	}
}

func TestRemoteRecentLocationKeepsWindowsContainerDrive(t *testing.T) {
	target := openidea.RemoteTarget{
		Kind: openidea.RemoteTargetDevContainer, Folder: `C:\Users\me\project`,
		Config: ".devcontainer/devcontainer.json",
	}
	root := "/workspaces/project"
	location := remoteProjectLocation(target, root)
	if location != "devcontainer://C%3A%5CUsers%5Cme%5Cproject:.devcontainer%2Fdevcontainer.json/workspaces/project" {
		t.Fatalf("container URI = %q", location)
	}
	for _, location := range []string{
		location,
		"devcontainer://C:%5CUsers%5Cme%5Cproject:.devcontainer%2Fdevcontainer.json/workspaces/project",
	} {
		got, gotRoot, ok := parseRemoteProjectLocation(location)
		if !ok || got != target || gotRoot != root {
			t.Fatalf("parse %q = %+v %q %v", location, got, gotRoot, ok)
		}
	}
}

func TestRemoteRecentPresentationAndRetention(t *testing.T) {
	legacy := `\\wsl$\Ubuntu\home\me\app`
	canonical := "wsl://Ubuntu/home/me/app"
	stored := sessionRecents(Session{RecentProjects: []string{legacy, canonical}})
	if len(stored) != 1 || stored[0].Path != canonical || stored[0].Name != "app" {
		t.Fatalf("migrated remote recents = %+v", stored)
	}
	project := RecentProject{Path: "ssh://build/srv/app", RemoteHost: "user@host", Branch: "old"}
	m := &Model{recents: []RecentProject{project}}
	if got := recentProjectDisplayPath(project); got != "user@host:/srv/app" {
		t.Fatalf("display path = %q", got)
	}
	if len(m.filteredRecentsFor("user@host", "")) != 1 || m.branchOf(project.Path) != "" ||
		len(m.welcomeBranchLoading) != 0 {
		t.Fatal("remote recent did not search by host or attempted to resolve a local branch")
	}

	for range maxRecentProjects + 1 {
		m.recents = append(m.recents, RecentProject{Path: t.TempDir()})
	}
	for i := range maxRemoteRecentProjects + 1 {
		m.recents = append(m.recents, RecentProject{Path: fmt.Sprintf("ssh://build/srv/project-%d", i)})
	}
	retained := normalizeRecentProjects(m.recents)
	if len(retained) != maxRecentProjects+maxRemoteRecentProjects {
		t.Fatalf("retained %d entries", len(retained))
	}
	if got := retained[len(retained)-1].Path; got != fmt.Sprintf("ssh://build/srv/project-%d", maxRemoteRecentProjects-2) {
		t.Fatalf("last remote retained = %q", got)
	}
}

func TestRemoteRecentHidesOnlyTheCurrentTargetAndRoot(t *testing.T) {
	m := &Model{recents: []RecentProject{
		{Path: "ssh://a/srv/app"},
		{Path: "ssh://b/srv/app"},
		{Path: "ssh://a/srv/other"},
		{Path: "/srv/app"},
	}}
	m.setRoot("/srv/app")
	m.remote.session = &openidea.RemoteSession{
		Target: openidea.RemoteTarget{Kind: openidea.RemoteTargetSSH, Config: "a"}, Root: "/srv/app",
	}
	m.showRecentProjectsPopup()
	matches := m.recentProjectsMatches()
	if len(matches) != 3 || matches[0].project.Path != "ssh://b/srv/app" || matches[2].project.Path != "/srv/app" {
		t.Fatalf("visible recents = %+v", matches)
	}
}

func TestProjectPopupFindsRemoteRecentsByHost(t *testing.T) {
	host := &remoteRecentWorkspaceHost{
		fakeWorkspaceHost: fakeWorkspaceHost{
			openProjects: []WorkspaceWindow{{Root: "ssh://first/srv/app"}},
		},
	}
	m := &Model{workspaceHost: host, recents: []RecentProject{
		{Path: "ssh://first/srv/app"},
		{Path: "ssh://second/srv/app", RemoteHost: "build.example"},
	}}
	got := projectPopupEntriesFor(m, "build.example")
	if len(got) != 1 || got[0].project.Path != "ssh://second/srv/app" || got[0].open {
		t.Fatalf("project search = %+v", got)
	}
	got = projectPopupEntriesFor(m, "first")
	if len(got) != 1 || got[0].project.Path != "ssh://first/srv/app" || !got[0].open {
		t.Fatalf("open project search = %+v", got)
	}
}
